from copy import deepcopy
from dataclasses import replace
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import grpc
from google.protobuf.json_format import MessageToDict, ParseDict
from google.protobuf.struct_pb2 import Struct
from poligon.intelligence.v1 import intelligence_pb2 as pb, intelligence_pb2_grpc as rpc
from poligon_intelligence.capabilities import publication
from poligon_intelligence.grpc_server import build_server, serve
from poligon_intelligence.models import loads
from poligon_intelligence.rpc_config import RpcConfig
from poligon_intelligence.service import Intelligence, Store

ROOT = Path(__file__).resolve().parents[1]
FIXTURES = ROOT / "contracts/fixtures/integration"


def fixture(name):
    return loads((FIXTURES / name).read_text(encoding="utf-8"))


class ConfigTests(unittest.TestCase):
    def test_integration_requires_distinct_role_secrets(self):
        for kwargs in ({}, {"platform_token": "platform"}, {"runner_token": "runner"},
                       {"platform_token": "same", "runner_token": "same"},
                       {"platform_token": "p", "runner_token": "r", "insecure_local": True},
                       {"platform_token": "p", "runner_token": "r", "token": "legacy"}):
            with self.subTest(config_keys=list(kwargs)), self.assertRaises(ValueError):
                RpcConfig(profile="integration", **kwargs)

    def test_legacy_environment_token_is_not_integration_authority(self):
        with patch.dict(os.environ, {"INTELLIGENCE_TOKEN": "legacy", "PLATFORM_SERVICE_TOKEN": "",
                                    "RUNNER_SERVICE_TOKEN": ""}):
            with self.assertRaises(ValueError): RpcConfig.from_environment("integration")

    def test_role_tokens_are_not_printed_by_config(self):
        config = RpcConfig(profile="integration", platform_token="platform-secret", runner_token="runner-secret")
        self.assertNotIn("platform-secret", repr(config))
        self.assertNotIn("runner-secret", repr(config))

    def test_invalid_configuration_fails_before_database_creation(self):
        with tempfile.TemporaryDirectory(dir=Path(__file__).parent) as tmp:
            path = Path(tmp) / "never-created.sqlite3"
            with patch.dict(os.environ, {"PLATFORM_SERVICE_TOKEN": "", "RUNNER_SERVICE_TOKEN": ""}):
                with self.assertRaises(ValueError): serve(db=str(path), profile="integration")
            self.assertFalse(path.exists())

    def test_configuration_rejects_malformed_version_ids(self):
        with self.assertRaises(ValueError):
            RpcConfig(profile="integration", platform_token="p", runner_token="r", simulator_version_id="not-a-uuid")


class IntegrationProfileTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory(dir=Path(__file__).parent)
        ids = fixture("fixture-info.json")["version_ids"]
        self.config = RpcConfig(profile="integration", platform_token="fixture-platform-token", runner_token="fixture-runner-token",
                                simulator_version_id=ids["simulator"], evaluator_version_id=ids["evaluator"])
        self.service = Intelligence(Store(Path(self.tmp.name) / "integration.sqlite3"))
        self.start(self.config)

    def start(self, config):
        self.server = build_server(self.service, config=config)
        self.port = self.server.add_insecure_port("127.0.0.1:0")
        self.server.start()
        self.channel = grpc.insecure_channel(f"127.0.0.1:{self.port}")
        self.client = rpc.IntelligenceServiceStub(self.channel)

    def stop(self):
        self.channel.close()
        self.server.stop(0).wait()

    def tearDown(self):
        self.stop()
        self.tmp.cleanup()

    def call(self, name, request, role="platform", metadata=None):
        value = self.config.platform_token if role == "platform" else self.config.runner_token
        md = metadata if metadata is not None else [("authorization", "Bearer " + value)]
        return getattr(self.client, name)(request, timeout=3, metadata=md)

    def open(self):
        return self.call("OpenSimulation", ParseDict(fixture("open-request.json"), pb.OpenSimulationRequest()), "runner")

    def test_platform_validation_and_both_configured_capabilities(self):
        output = self.call("ValidateScenario", ParseDict(fixture("validate-request.json"), Struct()))
        self.assertEqual(MessageToDict(output), fixture("validate-response.json"))
        for kind in ("simulator", "evaluator"):
            output = self.call("GetCapabilities", ParseDict(fixture(f"capabilities-{kind}-request.json"), Struct()))
            self.assertEqual(MessageToDict(output), fixture(f"capabilities-{kind}-response.json"))

    def test_runner_open_next_replay_finish_and_close(self):
        opened = self.open()
        self.assertEqual(opened, self.open())
        for index in range(3):
            request = ParseDict(fixture("next-request.json"), pb.NextClientActionRequest())
            request.simulation_id = opened.simulation_id
            request.step = index
            value = self.call("NextClientAction", request, "runner")
            self.assertEqual(value, self.call("NextClientAction", request, "runner"))
            self.assertEqual(loads(value.metadata_json)["validity"], "valid")
            self.assertEqual(value.action, "say" if index < 2 else "finish")
        request = ParseDict(fixture("close-request.json"), pb.CloseSimulationRequest())
        request.simulation_id = opened.simulation_id
        self.assertTrue(self.call("CloseSimulation", request, "runner").closed)
        self.assertTrue(self.call("CloseSimulation", request, "runner").closed)

    def test_method_permissions_matrix(self):
        requests = {
            "OpenSimulation": pb.OpenSimulationRequest(), "NextClientAction": pb.NextClientActionRequest(),
            "CloseSimulation": pb.CloseSimulationRequest(), "ValidateScenario": Struct(), "GetCapabilities": Struct(),
            "EvaluateSession": pb.EvaluateSessionRequest(),
        }
        denied = {"platform": ["OpenSimulation", "NextClientAction", "CloseSimulation", "EvaluateSession"],
                  "runner": ["ValidateScenario", "GetCapabilities", "EvaluateSession"]}
        for role, names in denied.items():
            for name in names:
                with self.subTest(role=role, method=name), self.assertRaises(grpc.RpcError) as error:
                    self.call(name, requests[name], role)
                self.assertEqual(error.exception.code(), grpc.StatusCode.PERMISSION_DENIED)
                self.assertNotIn("fixture-platform-token", error.exception.details())

    def test_missing_unknown_control_and_duplicate_credentials(self):
        for md in ([], [("authorization", "Bearer unknown")], [("authorization", "Bearer control-token")],
                   [("authorization", "Bearer fixture-platform-token")] * 2):
            with self.subTest(header_count=len(md)), self.assertRaises(grpc.RpcError) as error:
                self.call("GetCapabilities", Struct(), metadata=md)
            self.assertEqual(error.exception.code(), grpc.StatusCode.UNAUTHENTICATED)

    def test_wrong_template_and_nested_mismatch_are_validation_errors(self):
        data = fixture("validate-request.json")
        data["template_id"] = "service-booking"
        result = MessageToDict(self.call("ValidateScenario", ParseDict(data, Struct())))
        self.assertEqual(result, fixture("validate-error-response.json"))
        for field in ("client_goal", "actor_customer_ref", "fault_rules", "initial_fixture", "limits"):
            bad = fixture("validate-request.json")
            bad[field] = "wrong"
            with self.subTest(field=field):
                result = MessageToDict(self.call("ValidateScenario", ParseDict(bad, Struct())))
                self.assertTrue(result["errors"])

    def test_initial_orders_unknown_versions_and_voice_are_not_supported(self):
        for field, value in (("template_version", "v2"), ("environment_version_id", self.config.evaluator_version_id),
                             ("simulator_version_id", self.config.evaluator_version_id), ("modality", "voice")):
            data = fixture("validate-request.json"); data[field] = value
            with self.subTest(field=field):
                self.assertTrue(MessageToDict(self.call("ValidateScenario", ParseDict(data, Struct())))["errors"])
        data = fixture("validate-request.json"); data["initial_fixture"]["orders"] = []
        self.assertTrue(MessageToDict(self.call("ValidateScenario", ParseDict(data, Struct())))["errors"])

    def test_unconfigured_versions_have_no_demo_fallback(self):
        self.stop()
        self.start(replace(self.config, simulator_version_id=None, evaluator_version_id=None))
        result = MessageToDict(self.call("GetCapabilities", ParseDict(fixture("capabilities-evaluator-request.json"), Struct())))
        self.assertFalse(result["supported"])
        self.assertTrue(any(e["code"] == "VERSION_UNAVAILABLE" for e in result["errors"]))

    def test_published_profile_does_not_claim_model_mode(self):
        request = ParseDict(fixture("open-request.json"), pb.OpenSimulationRequest()); request.mode = "model"
        with self.assertRaises(grpc.RpcError) as error: self.call("OpenSimulation", request, "runner")
        self.assertEqual(error.exception.code(), grpc.StatusCode.INVALID_ARGUMENT)

    def test_unknown_capability_kind_has_structured_error(self):
        for kind in ("unknown", 7, [], {}):
            request = fixture("capabilities-simulator-request.json"); request["kind"] = kind
            with self.subTest(kind_type=type(kind).__name__):
                result = MessageToDict(self.call("GetCapabilities", ParseDict(request, Struct())))
                self.assertFalse(result["supported"])
                self.assertTrue(result["errors"])

    def test_scope_and_step_conflicts_survive_new_authentication(self):
        opened = self.open()
        request = ParseDict(fixture("next-request.json"), pb.NextClientActionRequest()); request.simulation_id = opened.simulation_id
        self.call("NextClientAction", request, "runner")
        request.agent_messages.append("changed payload")
        with self.assertRaises(grpc.RpcError) as error: self.call("NextClientAction", request, "runner")
        self.assertEqual(error.exception.code(), grpc.StatusCode.ALREADY_EXISTS)
        request.context.attempt_no = 2
        with self.assertRaises(grpc.RpcError) as error: self.call("NextClientAction", request, "runner")
        self.assertEqual(error.exception.code(), grpc.StatusCode.NOT_FOUND)

    def test_unsafe_struct_numbers_are_rejected(self):
        data = fixture("validate-request.json")
        data["client_known_facts"]["unsafe"] = 2**53
        result = MessageToDict(self.call("ValidateScenario", ParseDict(data, Struct())))
        self.assertEqual(result["errors"][0]["code"], "INVALID_STRUCT")
        request = fixture("capabilities-simulator-request.json"); request["scenario"] = data
        result = MessageToDict(self.call("GetCapabilities", ParseDict(request, Struct())))
        self.assertFalse(result["supported"])
        self.assertEqual(result["errors"][0]["code"], "INVALID_STRUCT")


class PublishedContractsTests(unittest.TestCase):
    def test_published_capability_file_matches_actual_implementation(self):
        self.assertEqual(loads((ROOT / "contracts/capabilities.v1.json").read_text()), publication())
        self.assertFalse(fixture("fixture-info.json")["catalog_registered"])

    def test_upstream_snapshots_are_exact_provider_git_blobs(self):
        import hashlib
        for row in loads((ROOT / "contracts/upstream.lock.json").read_text()):
            # This local blob read needs no per-command Git credential overrides.
            # Windows environment patching can remove an empty GIT_CONFIG_VALUE.
            source = subprocess.check_output(["git", "show", row["commit"] + ":" + row["path"]], cwd=ROOT,
                                             env=dict(os.environ, GIT_CONFIG_COUNT="0"))
            self.assertEqual((ROOT / "contracts/upstream" / row["path"]).read_bytes(), source, row["path"])
            self.assertEqual(hashlib.sha256(source).hexdigest(), row["sha256"])


if __name__ == "__main__": unittest.main()
