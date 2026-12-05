"""Boundary/recovery test doubles. Real shared services have a separate probe."""
import asyncio
from copy import deepcopy
from datetime import datetime, timedelta, timezone
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import AsyncMock, patch
from uuid import NAMESPACE_URL, uuid5

import nats
from poligon.control.v1 import control_pb2 as pb
from poligon_intelligence.capabilities import definition
from poligon_intelligence.evaluation import evaluate
from poligon_intelligence.evaluation_wire import ArtifactRef, ContractError, EvaluationJob, canonical_hash, sha, utc_text
from poligon_intelligence.evaluation_worker import DurableState, EvaluationWorker, Guard, frozen_plan
from poligon_intelligence.material_adapter import collect_materials, ndjson
from poligon_intelligence.models import dumps, loads
from poligon_intelligence.platform_catalog import load_catalog
from poligon_intelligence.scenario_export import platform_definition
from poligon_intelligence.scenarios import catalog
from poligon_intelligence.worker_transport import Cancellation, ControlClient, LeaseLost, WorkerConfig

ROOT = Path(__file__).resolve().parents[1]


def uid(name):
    return str(uuid5(NAMESPACE_URL, "evaluation-unit-test/" + name))


def fixture(duplicate=False):
    scope = dict(project_id=uid("project"), run_id=uid("run"), session_id=uid("session"), attempt_no=1)
    shared = load_catalog()
    scenario = catalog()["timeout-after-save"]
    external = platform_definition(scenario)
    versions = {kind + "_version_id": shared.version(kind)["id"] for kind in ("environment", "simulator", "evaluator")}
    versions.update(agent_version_id=uid("agent"), scenario_version_id=uid("scenario"))
    plan = dict(schema_version=1, context=scope, versions=versions, seed=42, scenario=external,
        agent={"schema_version": 1, "adapter": "http-json-v1", "endpoint": "http://127.0.0.1:12345"},
        **{kind: shared.version(kind)["definition"] for kind in ("environment", "simulator", "evaluator")})
    plan["version_hashes"] = {key: canonical_hash(plan[key]) for key in ("agent", "scenario", "environment", "simulator", "evaluator")}
    blobs = {}
    def source(name, raw, mime="application/json"):
        if not isinstance(raw, bytes): raw = dumps(raw).encode()
        ref = ArtifactRef(artifact_id=uid(name), sha256=sha(raw), size_bytes=str(len(raw)), kind=name, mime=mime)
        blobs[ref.artifact_id] = raw
        return ref
    state = loads((ROOT / "contracts/upstream/environment/contracts/fixtures/snapshot.json").read_bytes())
    state["clients"] = deepcopy(scenario.initial.clients)
    state["slots"] = deepcopy(scenario.initial.slots)
    order = next(iter(state["orders"].values()))
    for key in ("address", "date", "time_window"):
        order[key] = getattr(scenario.expected, key)
    if duplicate:
        state["orders"]["ord-unit-2"] = {**order, "id": "ord-unit-2"}
        state["total_orders_count"] = state["active_orders_count"] = 2
    snapshot = source("environment_snapshot", state)
    final = dict(schema_version=1, context=scope, environment_session_id=state["session_id"],
        snapshot_sha256=snapshot.sha256, snapshot_finalized=True, audit_complete=True)
    audit = {"id": "final-unit", "session_id": state["session_id"], "timestamp": utc_text(), "action": "FINALIZE_ATTEMPT",
             "entity_type": "session", "entity_id": state["session_id"], "after_state": final}
    audit_ref = source("environment_audit", dumps(audit).encode()+b"\n", "application/x-ndjson")
    def event(seq, kind, payload):
        return {**scope, "schema_version": 1, "producer_event_id": uid("event-"+str(seq)), "session_seq": seq,
                "event_kind": kind, "occurred_at": utc_text(), "payload": payload}
    events = [event(2, "simulation.status", {"validity": "valid", "reason": "script_exhausted"}),
              event(7, "session.ended", {"termination_reason": "client_finished"})]
    conversation = source("conversation", b"".join(dumps(v).encode()+b"\n" for v in events), "application/x-ndjson")
    tools = source("tool_calls", b"", "application/x-ndjson")
    manifest = {**scope, "schema_version": 1, "versions": versions, "seed": 42, "execution_status": "executed",
        "termination_reason": "client_finished", "audio_refs": [], "usage": {},
        "timestamps": {"started_at": "2026-12-05T00:00:00Z", "finished_at": "2026-12-05T00:00:01Z"},
        **{key+"_ref": ref.model_dump() for key, ref in (("conversation", conversation), ("tool_calls", tools),
              ("environment_snapshot", snapshot), ("environment_audit", audit_ref))}}
    manifest_ref = source("execution_manifest", manifest)
    envelope = {**scope, "schema_version": 1, "message_id": uid("command"), "producer_event_id": uid("command"),
        "type": "evaluation.execute.v1", "producer": "platform", "occurred_at": utc_text(), "correlation_id": scope["run_id"],
        "traceparent": "", "causation_id": None, "payload": {"evaluation_id": uid("evaluation"),
        "manifest_ref": manifest_ref.model_dump(), "manifest_sha256": manifest_ref.sha256,
        "evaluator_version_id": versions["evaluator_version_id"]}}
    claim = pb.LeaseResponse(accepted=True, reason="ACCEPTED", lease_id=uid("lease"),
        lease_expires_at=(datetime.now(timezone.utc)+timedelta(seconds=30)).isoformat(),
        runtime_plan_ref=uid("plan"), runtime_plan_json=dumps(plan).encode(), runtime_plan_sha256=canonical_hash(plan),
        evaluation_definition_json=dumps(definition("evaluator")).encode(),
        evaluation_version_id=versions["evaluator_version_id"], evaluation_definition_sha256=canonical_hash(definition("evaluator")))
    return envelope, plan, claim, blobs


class WorkerTests(unittest.IsolatedAsyncioTestCase):
    async def collect(self, envelope, plan, blobs):
        registered = {}
        async def fetch(ref):
            raw = blobs[ref.artifact_id]
            if sha(raw) != ref.sha256 or len(raw) != int(ref.size_bytes): raise ContractError("test fetch integrity")
            return raw
        async def register(name, raw):
            ref = ArtifactRef(artifact_id=uid("derived-"+name), sha256=sha(raw), size_bytes=str(len(raw)), kind="diagnostics", mime="application/json")
            registered[name] = (ref, raw)
            return ref
        result = await collect_materials(EvaluationJob.parse(dumps(envelope).encode()), plan, fetch, register)
        return result, registered

    async def test_real_format_maps_normalized_evidence_and_verdicts(self):
        for duplicate, verdict in ((False, "pass"), (True, "fail")):
            env, plan, _, blobs = fixture(duplicate)
            materials, registered = await self.collect(env, plan, blobs)
            self.assertEqual(evaluate(materials).verdict, verdict)
            self.assertTrue(materials.journal_complete and materials.snapshot_finalized and materials.audit_complete)
            self.assertEqual(materials.simulation_validity, "valid")
            mapping = loads(registered["provenance"][1])
            self.assertEqual(mapping["journal"][1]["source_line"], 2)
            self.assertEqual(mapping["journal"][1]["normalized_pointer"], "/1")
            self.assertNotEqual(materials.journal.artifact_id, env["payload"]["manifest_ref"]["artifact_id"])

    async def mutate(self, target, transform):
        env, plan, _, blobs = fixture()
        manifest = loads(blobs[env["payload"]["manifest_ref"]["artifact_id"]])
        ref = manifest[target+"_ref"]
        raw = blobs[ref["artifact_id"]]
        raw = transform(raw)
        ref["sha256"], ref["size_bytes"] = sha(raw), str(len(raw))
        blobs[ref["artifact_id"]] = raw
        new_manifest = dumps(manifest).encode()
        mref = env["payload"]["manifest_ref"]
        mref["sha256"], mref["size_bytes"] = sha(new_manifest), str(len(new_manifest))
        env["payload"]["manifest_sha256"] = mref["sha256"]
        blobs[mref["artifact_id"]] = new_manifest
        return await self.collect(env, plan, blobs)

    async def test_missing_finalization_is_unknown_not_invented_complete(self):
        materials, _ = await self.mutate("environment_audit", lambda raw: b"")
        self.assertFalse(materials.audit_complete or materials.snapshot_finalized)
        self.assertEqual(evaluate(materials).verdict, "inconclusive")

    async def test_missing_end_is_unknown_and_invalid_is_sticky(self):
        materials, _ = await self.mutate("conversation", lambda raw: raw.splitlines(keepends=True)[0])
        self.assertFalse(materials.journal_complete)
        self.assertEqual(materials.simulation_validity, "unknown")
        def invalid(raw):
            rows = [loads(line) for line in raw.splitlines()]
            first = deepcopy(rows[0]); first["payload"] = {"validity": "invalid", "reason": "bad model"}
            first["session_seq"], first["producer_event_id"] = 1, uid("invalid")
            return b"".join(dumps(x).encode()+b"\n" for x in [first, *rows])
        materials, _ = await self.mutate("conversation", invalid)
        self.assertEqual(materials.simulation_validity, "invalid")
        self.assertEqual(evaluate(materials).verdict, "inconclusive")

    async def test_wrong_finalization_scope_hash_and_position_refused(self):
        for key in ("context", "snapshot_sha256", "environment_session_id"):
            def change(raw):
                row = loads(raw)
                row["after_state"][key] = {} if key == "context" else "bad"
                return dumps(row).encode()+b"\n"
            with self.subTest(key=key), self.assertRaises((ValueError, ContractError)):
                await self.mutate("environment_audit", change)
        with self.assertRaises(ContractError):
            await self.mutate("environment_audit", lambda raw: raw+raw)

    async def test_journal_scope_conflicts_and_truncation_refused(self):
        for case in ("scope", "sequence", "id", "truncated"):
            def change(raw):
                rows = [loads(line) for line in raw.splitlines()]
                if case == "truncated": return raw[:-1]
                if case == "scope": rows[0]["attempt_no"] = 2
                if case == "sequence": rows[1]["session_seq"] = rows[0]["session_seq"]
                if case == "id": rows[1]["producer_event_id"] = rows[0]["producer_event_id"]
                return b"".join(dumps(x).encode()+b"\n" for x in rows)
            with self.subTest(case=case), self.assertRaises(ValueError):
                await self.mutate("conversation", change)

    async def test_source_hash_mismatch_refused(self):
        env, plan, _, blobs = fixture()
        blobs[env["payload"]["manifest_ref"]["artifact_id"]] += b" "
        with self.assertRaises(ContractError): await self.collect(env, plan, blobs)

    async def test_source_audit_id_collision_preserves_each_occurrence_and_mapping(self):
        def collision(raw):
            marker = loads(raw)
            row = {"id": "evt-wall-clock-collision", "session_id": marker["session_id"], "timestamp": marker["timestamp"],
                   "action": "CREATE_ORDER", "entity_type": "order", "entity_id": "ord-1001", "response_status": 201}
            failed_response = {**row, "response_status": 504, "fault_injected": "timeout_after_save"}
            return b"".join(dumps(r).encode()+b"\n" for r in (row, failed_response, marker))
        materials, registered = await self.mutate("environment_audit", collision)
        rows = loads(materials.audit.content)["events"]
        self.assertEqual(len({r["id"] for r in rows}), 3)
        self.assertEqual([r["response_status"] for r in rows[:2]], [201,504])
        mapping = loads(registered["provenance"][1])["audit"]
        self.assertEqual(mapping[0]["source_event_id"], mapping[1]["source_event_id"])
        self.assertNotEqual(mapping[0]["source_line"], mapping[1]["source_line"])
        self.assertEqual(mapping[1]["normalized_event_id"], rows[1]["id"])
        self.assertEqual(evaluate(materials).verdict, "pass")

    async def test_go_nil_message_slice_is_empty_only_in_derived_journal(self):
        def tool_only(raw):
            rows = [loads(line) for line in raw.splitlines()]
            message = {**rows[0], "producer_event_id": uid("tool-only-agent"), "session_seq": 3,
                       "event_kind": "agent.message", "payload": {"messages": None}}
            return b"".join(dumps(r).encode()+b"\n" for r in (rows[0],message,rows[1]))
        materials, registered = await self.mutate("conversation", tool_only)
        self.assertEqual(loads(materials.journal.content)[1]["payload"]["messages"], [])
        self.assertEqual(loads(registered["provenance"][1])["journal"][1]["normalizations"], ["/payload/messages:null_to_empty_array"])
        self.assertEqual(evaluate(materials).verdict, "pass")

    async def test_manifest_frozen_seed_and_versions_checked(self):
        env, plan, _, blobs = fixture()
        plan["seed"] += 1
        with self.assertRaises(ContractError): await self.collect(env, plan, blobs)

    async def test_manual_evaluator_assignment_does_not_use_old_plan_id(self):
        env, plan, claim, _ = fixture()
        env["payload"]["evaluator_version_id"] = uid("manual-evaluator")
        claim.evaluation_version_id = env["payload"]["evaluator_version_id"]
        self.assertEqual(frozen_plan(EvaluationJob.parse(dumps(env).encode()), claim), plan)
        claim.evaluation_definition_sha256 = "0" * 64
        with self.assertRaises(ContractError): frozen_plan(EvaluationJob.parse(dumps(env).encode()), claim)

    async def test_durable_terminal_survives_restart_and_lost_puback(self):
        env, plan, claim, _ = fixture()
        job = EvaluationJob.parse(dumps(env).encode())
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp)/"worker.sqlite3"
            state = DurableState(path).open(job, dumps(env).encode())
            identity = state.worker_id
            worker = EvaluationWorker(None, state, None)
            worker.terminal(job, "failed", {"error_code": "DEPENDENCY_UNAVAILABLE", "retryable": True})
            expected = deepcopy(state.data["terminal"])
            state.close()
            state = DurableState(path).open(job, dumps(env).encode())
            self.assertEqual(state.worker_id, identity)
            self.assertEqual(state.data["terminal"], expected)
            js = SimpleNamespace(publish=AsyncMock(side_effect=[nats.errors.TimeoutError(), object()]))
            msg = SimpleNamespace(ack_sync=AsyncMock())
            guard = Guard(SimpleNamespace(), job, claim)
            worker = EvaluationWorker(None, state, js)
            await worker.publish_terminal(job, guard, msg)
            self.assertEqual(js.publish.await_args_list[0], js.publish.await_args_list[1])
            self.assertEqual(msg.ack_sync.await_count, 1)
            state.close()

    async def test_conflicting_command_and_database_concurrency_refused(self):
        env, _, _, _ = fixture()
        job = EvaluationJob.parse(dumps(env).encode())
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp)/"worker.sqlite3"
            state = DurableState(path).open(job, dumps(env).encode())
            try:
                with self.assertRaises(ValueError): DurableState(path)
                with self.assertRaises(ContractError): state.open(job, dumps(env).encode()+b" ")
            finally: state.close()

    async def test_lease_expiry_and_cancel_block_new_work(self):
        env, _, claim, _ = fixture()
        guard = Guard(None, EvaluationJob.parse(dumps(env).encode()), claim)
        guard.cancelled = True
        with self.assertRaises(Cancellation): guard.check()
        guard.check(allow_cancel=True)
        guard.until = 0
        with self.assertRaises(LeaseLost): guard.check(allow_cancel=True)

    async def test_grant_and_register_retry_keep_upload_identity(self):
        env, _, claim, _ = fixture()
        job = EvaluationJob.parse(dumps(env).encode())
        config = WorkerConfig("127.0.0.1:9090", "test-token", "nats://127.0.0.1:4222", "test-password", ("127.0.0.1:9000",), "unused")
        control = ControlClient(config, uid("worker"))
        raw = b'{"diagnostic":true}'
        metadata = {"artifact_id": uid("registered"), "sha256": sha(raw), "size_bytes": len(raw), "mime": "application/json", "kind": "diagnostics"}
        import base64
        grant = pb.ArtifactResponse(upload_id=uid("upload"), object_key="test/key", signed_url="http://127.0.0.1:9000/test",
            expires_at=claim.lease_expires_at, required_headers={"Content-Type":"application/json", "Content-Length":str(len(raw)),
            "X-Amz-Checksum-Sha256":base64.b64encode(bytes.fromhex(sha(raw))).decode()})
        control.call = AsyncMock(side_effect=[grant, OSError("lost Register response"), pb.ArtifactResponse(artifact_ref=pb.ArtifactRef(**metadata))])
        control.transfer = lambda *a, **k: None
        with tempfile.TemporaryDirectory() as tmp:
            state = DurableState(Path(tmp)/"db").open(job, dumps(env).encode())
            guard = Guard(None, job, claim)
            try:
                result = await control.register(job, guard, state, "proof", raw)
                calls = control.call.await_args_list
                self.assertEqual(calls[1].args[1], calls[2].args[1])
                self.assertEqual(result.artifact_id, uid("registered"))
                self.assertEqual(len([c for c in calls if c.args[0]=="PrepareArtifactUpload"]), 1)
                with self.assertRaises(ContractError): await control.register(job, guard, state, "proof", raw+b" ")
            finally:
                state.close()
                await control.close()

    async def test_storage_host_and_redirect_boundary(self):
        config = WorkerConfig("127.0.0.1:9090", "token", "nats://127.0.0.1:4222", "pass", ("127.0.0.1:9000",), "unused")
        control = ControlClient(config, uid("worker"))
        try:
            for url in ("http://evil.test/blob", "http://user:pass@127.0.0.1:9000/blob", "file:///blob"):
                with self.subTest(url=url), self.assertRaises(ContractError): control.check_url(url, "2099-01-01T00:00:00Z")
        finally: await control.close()

    async def drive(self, mode):
        env, plan, claim, blobs = fixture()
        if mode == "tampered": blobs[env["payload"]["manifest_ref"]["artifact_id"]] += b" "
        if mode == "capacity": claim.accepted, claim.reason = False, "CAPACITY_EXCEEDED"
        async def call(method, request):
            reply = pb.LeaseResponse(); reply.CopyFrom(claim)
            if method == "HeartbeatEvaluation":
                if mode == "lease_lost": reply.accepted = False
                if mode == "cancel": reply.cancel_requested = True
            return reply
        async def fetch(job, guard, ref):
            guard.check()
            raw = blobs[ref.artifact_id]
            if sha(raw) != ref.sha256: raise ContractError("test fetch SHA")
            return raw
        async def register(job, guard, state, name, raw, kind="diagnostics"):
            guard.check()
            ref = ArtifactRef(artifact_id=uid("drive-"+name), sha256=sha(raw), size_bytes=str(len(raw)), kind=kind, mime="application/json")
            return ref
        control = SimpleNamespace(call=call, lease_request=lambda *a: None, fetch=fetch, register=register)
        msg = SimpleNamespace(data=dumps(env).encode(), ack_sync=AsyncMock(), nak=AsyncMock(), term=AsyncMock(), in_progress=AsyncMock())
        js = SimpleNamespace(publish=AsyncMock())
        with tempfile.TemporaryDirectory() as tmp:
            state = DurableState(Path(tmp)/"state")
            try: await EvaluationWorker(control, state, js).process(msg)
            finally: state.close()
        return msg, js

    async def test_process_publishes_completed_before_ack(self):
        msg, js = await self.drive("success")
        self.assertEqual(loads(js.publish.await_args.args[1])["payload"]["verdict"], "pass")
        self.assertEqual(msg.ack_sync.await_count, 1)
        self.assertEqual(msg.nak.await_count, 0)

    async def test_process_corruption_is_failed_lifecycle_not_agent_fail(self):
        msg, js = await self.drive("tampered")
        event = loads(js.publish.await_args.args[1])
        self.assertEqual(event["type"], "evaluation.failed.v1")
        self.assertNotIn("verdict", event["payload"])

    async def test_process_capacity_and_expired_lease_never_publish(self):
        for mode in ("capacity", "lease_lost"):
            msg, js = await self.drive(mode)
            self.assertEqual(js.publish.await_count, 0)
            self.assertEqual(msg.nak.await_count, 1)

    async def test_process_cancellation_publishes_cancelled_lifecycle(self):
        msg, js = await self.drive("cancel")
        self.assertEqual(loads(js.publish.await_args.args[1])["type"], "evaluation.cancelled.v1")
        self.assertEqual(msg.ack_sync.await_count, 1)


if __name__ == "__main__": unittest.main()
