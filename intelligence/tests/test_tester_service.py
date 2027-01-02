import tempfile
import threading
import time
import unittest
from pathlib import Path
from unittest.mock import Mock
from uuid import uuid4

import grpc
from poligon.tester.v2 import tester_pb2 as pb, tester_pb2_grpc as rpc
from poligon_intelligence.grpc_server import build_server
from poligon_intelligence.models import loads
from poligon_intelligence.rpc_config import RpcConfig
from poligon_intelligence.service import Intelligence, Store
from poligon_intelligence.tester_service import LIMIT, METHODS, Rejection, TesterService, digest

FIXTURES = Path(__file__).resolve().parents[1] / "contracts/fixtures/tester"
AUTH = (("authorization", "Bearer tester-only"),)


def task(method="AnalyzeBrief", raw=None):
    if raw is None:
        raw = (FIXTURES / (method + "Input.json")).read_bytes()
    return pb.Task(key=pb.JobKey(project_id=str(uuid4()), job_id=str(uuid4())),
                   input_json=raw, input_sha256=digest(raw), deadline_unix_ms=int(time.time()*1000)+30000)


class TesterTests(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.root = Path(tmp.name)
        self.cfg = RpcConfig(profile="integration", platform_token="validator", runner_token="runner")
        self.handlers = {m: Mock(return_value=loads((FIXTURES / (m + "Output.json")).read_bytes())) for m in METHODS}
        self.start()

    def start(self):
        self.tester = TesterService("tester-only", self.root / "jobs.db", self.handlers)
        self.sim = Intelligence(Store(self.root / "sim.db"))
        self.server = build_server(self.sim, config=self.cfg, tester=self.tester)
        port = self.server.add_insecure_port("127.0.0.1:0")
        self.server.start()
        self.channel = grpc.insecure_channel(f"127.0.0.1:{port}", options=[("grpc.max_send_message_length", LIMIT*2)])
        self.stub = rpc.TesterServiceStub(self.channel)
        self.addCleanup(self.stop, self.server, self.channel)

    @staticmethod
    def stop(server, channel):
        channel.close()
        server.stop(0).wait()

    def call(self, request, method="AnalyzeBrief", auth=AUTH):
        return getattr(self.stub, method)(request, metadata=auth, timeout=5)

    def rejected(self, status, *args):
        with self.assertRaises(grpc.RpcError) as err:
            self.call(*args)
        self.assertEqual(err.exception.code(), status)

    def test_six_operations_and_replay_after_restart(self):
        self.assertEqual(len(METHODS), 6)
        requests = {m: task(m) for m in METHODS}
        results = {m: self.call(req, m) for m, req in requests.items()}
        self.stop(self.server, self.channel)
        self.start()
        for m, req in requests.items():
            with self.subTest(method=m):
                result = self.call(req, m)
                self.assertEqual(result, results[m])
                self.assertEqual(result.key, req.key)
                self.assertEqual(result.input_sha256, digest(req.input_json))
                self.assertEqual(result.output_sha256, digest(result.output_json))
                self.assertEqual(result.spent_minor, 0)
                self.handlers[m].assert_called_once()

    def test_authentication_and_profile(self):
        req = task()
        for auth in ((), AUTH+AUTH, (("authorization", "Bearer runner"),), (("authorization", "Bearer validator"),)):
            self.rejected(grpc.StatusCode.UNAUTHENTICATED, req, "AnalyzeBrief", auth)
            self.rejected(grpc.StatusCode.UNAUTHENTICATED, req.key, "Cancel", auth)
        self.handlers["AnalyzeBrief"].assert_not_called()
        with self.assertRaises(ValueError):
            build_server(self.sim, insecure_local=True, tester=self.tester)
        with self.assertRaises(ValueError):
            build_server(self.sim, config=self.cfg, tester=TesterService("runner", self.root / "other", {}))

    def test_validate_before_dispatch(self):
        wrong = task()
        wrong.input_sha256 = "0"*64
        bad_id = task()
        bad_id.key.job_id = "bad"
        for req in (wrong, bad_id, task(raw=b'{}'), task(raw=b'{"brief":1,"brief":2}'),
                    task(raw=b'\xff'), task("ValidatePlan")):
            self.rejected(grpc.StatusCode.INVALID_ARGUMENT, req)
        self.rejected(grpc.StatusCode.RESOURCE_EXHAUSTED, task(raw=b" " * LIMIT))
        late = task()
        late.deadline_unix_ms = 1
        self.rejected(grpc.StatusCode.DEADLINE_EXCEEDED, late)
        self.handlers["AnalyzeBrief"].assert_not_called()

    def test_conflict_and_project_scope(self):
        req = task()
        self.call(req)
        other = task("GeneratePlan")
        other.key.CopyFrom(req.key)
        self.rejected(grpc.StatusCode.ALREADY_EXISTS, other, "GeneratePlan")
        req.input_json += b" "
        req.input_sha256 = digest(req.input_json)
        self.rejected(grpc.StatusCode.ALREADY_EXISTS, req)
        req.key.project_id = str(uuid4())
        self.call(req)
        self.assertEqual(self.handlers["AnalyzeBrief"].call_count, 2)

    def test_repeat_and_cancel_while_running(self):
        req = task()
        entered, release = threading.Event(), threading.Event()
        handler = self.handlers["AnalyzeBrief"]

        def blocked(data, job):
            entered.set()
            release.wait(5)
            return handler.return_value

        handler.side_effect = blocked
        future = self.stub.AnalyzeBrief.future(req, metadata=AUTH, timeout=8)
        try:
            self.assertTrue(entered.wait(4))
            self.rejected(grpc.StatusCode.UNAVAILABLE, req)
            for _ in range(2):
                self.assertTrue(self.call(req.key, "Cancel").accepted)
        finally:
            release.set()
        with self.assertRaises(grpc.RpcError) as err:
            future.result(timeout=5)
        self.assertEqual(err.exception.code(), grpc.StatusCode.CANCELLED)
        self.rejected(grpc.StatusCode.CANCELLED, req)
        handler.assert_called_once()

    def test_invalid_result_and_stale_refusal(self):
        req = task()
        handler = self.handlers["AnalyzeBrief"]
        handler.side_effect = [{}, Rejection(grpc.StatusCode.FAILED_PRECONDITION, "Stale input"), handler.return_value]
        self.rejected(grpc.StatusCode.INTERNAL, req)
        self.rejected(grpc.StatusCode.FAILED_PRECONDITION, req)
        result = self.call(req)
        self.assertFalse(self.call(req.key, "Cancel").accepted)
        self.assertEqual(result, self.call(req))

    def test_no_fallback_to_example(self):
        self.tester.handlers.clear()
        self.rejected(grpc.StatusCode.UNIMPLEMENTED, task())
