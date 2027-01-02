"""Proposed provider-owned RPC adapter. Local-only server, no broker/lease worker."""
from concurrent import futures
import hmac
import os
import math

import grpc
from google.protobuf.json_format import MessageToDict, ParseDict
from google.protobuf.struct_pb2 import Struct

from poligon.intelligence.v1 import intelligence_pb2 as pb, intelligence_pb2_grpc as rpc
from .models import ID, Scenario, Scope, SessionMaterials, dumps, loads
from .providers import ModelOutputError
from .capabilities import definition, definition_hash, schema_hashes
from .rpc_config import RpcConfig
from .service import Call, Cancelled, Conflict, Intelligence, Missing, Store
from pydantic import TypeAdapter


class Adapter(rpc.IntelligenceServiceServicer):
    def __init__(self, service, token="", insecure_local=False, *, config=None):
        if config is not None and (token or insecure_local):
            raise ValueError("do not combine explicit RPC config with legacy authentication")
        self.service = service
        self.config = config or RpcConfig(token=token, insecure_local=insecure_local,
            simulator_version_id=os.environ.get("INTELLIGENCE_SIMULATOR_VERSION_ID") or None,
            evaluator_version_id=os.environ.get("INTELLIGENCE_EVALUATOR_VERSION_ID") or None)

    def authorize(self, context, method):
        cfg = self.config
        if cfg.profile == "standalone" and not cfg.token:
            return
        values = [v for k, v in context.invocation_metadata() if k == "authorization"]
        if len(values) != 1 or not isinstance(values[0], str):
            context.abort(grpc.StatusCode.UNAUTHENTICATED, "one service credential required")
        supplied = values[0].encode("utf-8")
        def matches(token):
            return bool(token) and hmac.compare_digest(supplied, ("Bearer " + token).encode())
        if cfg.profile == "standalone":
            if not matches(cfg.token):
                context.abort(grpc.StatusCode.UNAUTHENTICATED, "service credential required")
            return
        role = "platform" if matches(cfg.platform_token) else "runner" if matches(cfg.runner_token) else None
        if role is None:
            context.abort(grpc.StatusCode.UNAUTHENTICATED, "service credential required")
        required_role = {"ValidateScenario": "platform", "GetCapabilities": "platform",
                         "OpenSimulation": "runner", "NextClientAction": "runner", "CloseSimulation": "runner"}.get(method)
        if role != required_role:
            context.abort(grpc.StatusCode.PERMISSION_DENIED, "service role is not permitted for method")

    def invoke(self, context, method, operation):
        self.authorize(context, method)
        remaining = context.time_remaining()
        if remaining is None or remaining > 30:
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, "explicit deadline <=30s required")
        call = Call(remaining, active=context.is_active)
        try:
            return operation(call)
        except Conflict:
            context.abort(grpc.StatusCode.ALREADY_EXISTS, "conflicting request or step")
        except Missing:
            context.abort(grpc.StatusCode.NOT_FOUND, "simulation not found in execution scope")
        except Cancelled:
            context.abort(grpc.StatusCode.CANCELLED, "request cancelled")
        except TimeoutError:
            context.abort(grpc.StatusCode.DEADLINE_EXCEEDED, "deadline exceeded")
        except ModelOutputError:
            context.abort(grpc.StatusCode.FAILED_PRECONDITION, "SIMULATION_INVALID: model response violates scenario")
        except (ValueError, TypeError, RecursionError):
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, "invalid v1 input")
        except OSError:
            context.abort(grpc.StatusCode.UNAVAILABLE, "dependency unavailable")
        except Exception:
            # Raw inputs/provider errors may contain secrets or hostile transcript strings.
            context.abort(grpc.StatusCode.INTERNAL, "internal Intelligence error")

    def scope(self, request):
        TypeAdapter(ID).validate_python(request.request_id)
        return Scope(project_id=request.context.project_id, run_id=request.context.run_id,
                     session_id=request.context.session_id, attempt_no=request.context.attempt_no)

    def OpenSimulation(self, request, context):
        def operation(call):
            if self.config.profile == "integration" and request.mode != "scripted":
                raise ValueError("integration v1 supports the published scripted definition only")
            value = self.service.open(self.scope(request), request.request_id,
                Scenario.model_validate(loads(request.scenario_json)), request.seed, request.mode, call)
            return pb.OpenSimulationResponse(**value)
        return self.invoke(context, "OpenSimulation", operation)

    def NextClientAction(self, request, context):
        def operation(call):
            TypeAdapter(ID).validate_python(request.simulation_id)
            value = self.service.next(self.scope(request), request.request_id, request.simulation_id,
                request.step, list(request.agent_messages), call)
            return pb.NextClientActionResponse(simulation_id=value["simulation_id"], step=value["step"],
                **value["action"], metadata_json=dumps(value["metadata"]).encode())
        return self.invoke(context, "NextClientAction", operation)

    def CloseSimulation(self, request, context):
        def operation(call):
            TypeAdapter(ID).validate_python(request.simulation_id)
            return pb.CloseSimulationResponse(**self.service.close(self.scope(request), request.request_id, request.simulation_id, call))
        return self.invoke(context, "CloseSimulation", operation)

    def EvaluateSession(self, request, context):
        def operation(call):
            scope = self.scope(request)
            materials = SessionMaterials.model_validate(loads(request.materials_json))
            if materials.context != scope:
                raise ValueError("RPC/body scope mismatch")
            result = self.service.evaluate(materials, request.request_id, call, request.quality)
            return pb.EvaluateSessionResponse(assessment_json=dumps(result).encode())
        return self.invoke(context, "EvaluateSession", operation)

    def ValidateScenario(self, request, context):
        def operation(call):
            try:
                data = struct_data(request)
            except ValueError:
                if self.config.profile != "integration":
                    raise
                return ParseDict({"errors": [{"path": "/", "code": "INVALID_STRUCT",
                    "message": "Struct numbers must be finite and integers must be JSON-safe"}], "warnings": []}, Struct())
            if self.config.profile == "integration":
                return ParseDict({"errors": integration_issues(data, self.config), "warnings": []}, Struct())
            try:
                scenario = platform_scenario(data)
                Scenario.model_validate(scenario)
                errors = []
            except (ValueError, KeyError, TypeError):
                errors = [{"path": "/", "code": "UNSUPPORTED_SCENARIO", "message": "Use an Intelligence MVP definition in client_known_facts.intelligence_scenario"}]
            return ParseDict({"errors": errors, "warnings": []}, Struct())
        return self.invoke(context, "ValidateScenario", operation)

    def GetCapabilities(self, request, context):
        def operation(call):
            try:
                data = struct_data(request)
            except ValueError:
                if self.config.profile != "integration":
                    raise
                return ParseDict({"supported": False, "errors": [{"path": "/", "code": "INVALID_STRUCT",
                    "message": "Struct numbers must be finite and integers must be JSON-safe"}], "schema_hashes": schema_hashes()}, Struct())
            version = data.get("version_id")
            kind = data.get("kind")
            expected_version = self.config.simulator_version_id if kind == "simulator" else self.config.evaluator_version_id
            if self.config.profile == "integration":
                supported_kind = isinstance(kind, str) and kind in {"simulator", "evaluator"}
                issues = integration_issues(data.get("scenario", {}), self.config)
                if not supported_kind or data.get("modality") != "text":
                    issues.append({"path": "/", "code": "UNSUPPORTED", "message": "Supported kinds: simulator/evaluator; modality: text"})
                if not expected_version or version != expected_version:
                    issues.append({"path": "/version_id", "code": "VERSION_UNAVAILABLE", "message": "Version ID must be configured from the published Platform catalog"})
                value = {"supported": not issues, "errors": issues, "schema_hashes": schema_hashes()}
                if supported_kind:
                    value.update(capability_version=definition(kind)["capability_version"],
                                 definition=definition(kind), definition_sha256=definition_hash(kind))
                return ParseDict(value, Struct())
            from .demo import uid
            expected_version = expected_version or uid("simulator.v1" if kind == "simulator" else "evaluator.v1")
            supported = (data.get("modality") == "text" and kind in {"simulator", "evaluator"}
                         and version == expected_version)
            try:
                platform_scenario(data["scenario"])
            except (ValueError, KeyError, TypeError):
                supported = False
            return ParseDict({"supported": supported, "errors": [] if supported else [{"path": "/", "code": "UNSUPPORTED", "message": "Unregistered version, modality or scenario"}],
                              "schema_hashes": schema_hashes(),
                              "capability_version": "text.v1"}, Struct())
        return self.invoke(context, "GetCapabilities", operation)


def platform_scenario(data):
    """Explicit bridge for the open Struct proposal. Do not claim arbitrary scenarios work."""
    if not isinstance(data, dict) or not isinstance(data.get("limits"), dict):
        raise ValueError("scenario and limits must be objects")
    scenario = Scenario.model_validate(data["client_known_facts"]["intelligence_scenario"])
    if scenario.initial.orders:
        raise ValueError("pinned Runner/Environment cannot initialize existing orders")
    if (data.get("schema_version") != 1 or data.get("modality") != "text"
            or data.get("actor_customer_ref") != scenario.client_id or data.get("client_goal") != scenario.goal
            or data.get("fault_rules") != scenario.fault_rules
            or data.get("initial_fixture") != {"clients": list(scenario.initial.clients.values()),
                "slots": list(scenario.initial.slots.values())}
            or data.get("limits", {}).get("max_client_turns") != scenario.max_turns):
        raise ValueError("Platform/scenario mismatch")
    return scenario.model_dump()


def struct_data(request):
    # Struct uses doubles even for integer JSON fields. Convert exact safe integers
    # before strict provider schema validation; reject out-of-range values there.
    def normalize(value):
        if isinstance(value, float) and (not math.isfinite(value) or (value.is_integer() and abs(value) > 2**53 - 1)):
            raise ValueError("Struct contains a nonfinite or unsafe integer")
        if isinstance(value, float) and value.is_integer() and abs(value) <= 2**53 - 1:
            return int(value)
        if isinstance(value, dict):
            return {k: normalize(v) for k, v in value.items()}
        if isinstance(value, list):
            return [normalize(v) for v in value]
        return value
    return normalize(MessageToDict(request))


def integration_issues(data, config):
    """Validate the new profile against the published Environment and local rules."""
    errors = []
    def add(path, code, message):
        errors.append({"path": path, "code": code, "message": message})
    if not isinstance(data, dict):
        return [{"path": "/", "code": "INVALID_TYPE", "message": "Expected a scenario object"}]
    for field, expected in (("template_id", "field-service"), ("template_version", "v1"),
                            ("environment_version_id", "a0000000-0000-4000-8000-000000000001")):
        if data.get(field) != expected:
            add("/" + field, "UNSUPPORTED", "Expected published Environment " + expected)
    if type(data.get("schema_version")) is not int or data["schema_version"] != 1:
        add("/schema_version", "UNSUPPORTED", "Expected integer schema_version 1")
    if not config.simulator_version_id or data.get("simulator_version_id") != config.simulator_version_id:
        add("/simulator_version_id", "VERSION_UNAVAILABLE", "Configure the simulator ID registered by Platform")
    try:
        platform_scenario(data)
    except (ValueError, TypeError, KeyError):
        add("/client_known_facts/intelligence_scenario", "SCENARIO_MISMATCH",
            "Nested Scenario must agree with initial_fixture, goal, actor, limits and fault_rules; initial orders are unsupported")
    return errors


def build_server(service, token="", insecure_local=False, *, config=None, tester=None):
    if tester is not None:
        if not config or config.profile != "integration":
            raise ValueError("TesterService requires the integration profile")
        if tester.uses_token(config.runner_token):
            raise ValueError("Runner must not have TesterService access")
    server = grpc.server(futures.ThreadPoolExecutor(max_workers=8), options=[
        ("grpc.max_receive_message_length", 16 * 1024 * 1024), ("grpc.max_send_message_length", 16 * 1024 * 1024)])
    rpc.add_IntelligenceServiceServicer_to_server(Adapter(service, token, insecure_local, config=config), server)
    if tester is not None:
        from poligon.tester.v2 import tester_pb2_grpc
        tester_pb2_grpc.add_TesterServiceServicer_to_server(tester, server)
    return server


def serve(bind=None, db=None, insecure_local=False, provider=None, *, profile="standalone"):
    cfg = RpcConfig.from_environment(profile, insecure_local)
    bind = bind or os.environ.get("INTELLIGENCE_BIND") or ("127.0.0.1:9092" if profile == "integration" else "127.0.0.1:50053")
    db = db or os.environ.get("INTELLIGENCE_DB") or "output/intelligence.sqlite3"
    if not (bind.startswith("127.0.0.1:") or bind.startswith("[::1]:")):
        raise ValueError("MVP supports local loopback only; deployment TLS/authorization require team integration")
    tester = None
    if profile == "integration" and os.environ.get("TESTER_SERVICE_TOKEN"):
        from .analyzer import HANDLERS
        from .findings import explain_findings
        from .planner import handlers as planner_handlers
        from .tester_service import TesterService
        price = os.environ.get("TESTER_SESSION_PRICE_MINOR")
        tester = TesterService(os.environ["TESTER_SERVICE_TOKEN"],
                               os.environ.get("INTELLIGENCE_TESTER_DB") or str(db) + ".tester.sqlite3",
                               {**HANDLERS, **planner_handlers(int(price) if price else None),
                                "ExplainFindings": explain_findings})
    server = build_server(Intelligence(Store(db), provider), config=cfg, tester=tester)
    if not server.add_insecure_port(bind):
        raise OSError("cannot bind Intelligence server")
    server.start()
    print(f"Intelligence {profile} listening at {bind}", flush=True)
    try:
        server.wait_for_termination()
    except KeyboardInterrupt:
        server.stop(2).wait()
