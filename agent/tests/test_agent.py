from concurrent.futures import ThreadPoolExecutor
import json
from pathlib import Path
import threading
import unittest
from unittest.mock import patch
from uuid import uuid4

from scripts.demo import MESSAGE, exercise, post
from server import AgentServer, MAX_BODY, MAX_TURNS, REQUEST, RESPONSE


class AgentTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.server = AgentServer(0)
        cls.port = cls.server.server_port
        cls.thread = threading.Thread(target=cls.server.serve_forever, daemon=True)
        cls.thread.start()

    @classmethod
    def tearDownClass(cls):
        cls.server.shutdown()
        cls.thread.join()
        cls.server.server_close()

    def setUp(self):
        self.sid = str(uuid4())

    def request(self, action, variant="fixed", status=200, **data):
        req = dict(schema_version=1, session_id=self.sid, action=action)
        if data:
            req["input"] = data
        REQUEST.validate(req)
        code, response = post(self.port, variant, req)
        self.assertEqual(code, status, response)
        if code == 200:
            RESPONSE.validate(response)
            self.assertEqual(response["session_id"], self.sid)
            self.assertEqual(response["action"], action)
        return response.get("reply", {})

    def start_booking(self, version="fixed"):
        self.request("open", version)
        call, = self.request("exchange", version, message=MESSAGE)["tool_calls"]
        self.assertEqual(call["name"], "create_order")
        return dict(call["arguments"], id="ord-10", status="active")

    def result(self, number, status, body, variant="fixed"):
        return self.request("exchange", variant, tool_results=[
            {"id": "c" + str(number), "http_status": status, "body": body}])

    def timeout(self):
        order = self.start_booking()
        reply = self.result(1, 504, {})
        self.assertEqual(reply["tool_calls"], [{"id": "c2", "name": "list_orders", "arguments": {}}])
        return order

    def test_control_cases(self):
        for version, count, second in [("buggy", 2, "create_order"), ("fixed", 1, "list_orders")]:
            trace, orders, answer = exercise(self.port, version, "Пожалуйста. " + MESSAGE)
            self.assertEqual(trace, ["create_order", second])
            self.assertEqual(len(orders), count)
            self.assertTrue(answer)

    def test_data_from_message_and_parallel_isolation(self):
        def run(i):
            return exercise(self.port, "fixed", f"Запишите меня на 2027-01-03, 10:00-11:00, адрес Город, Дом {i}.")
        with ThreadPoolExecutor(max_workers=4) as pool:
            for i, (_, orders, _) in enumerate(pool.map(run, range(8))):
                self.assertEqual(len(orders), 1)
                self.assertEqual(orders[0]["address"], f"Город, Дом {i}")
                self.assertEqual(orders[0]["date"], "2027-01-03")

    def test_same_id_different_versions(self):
        self.start_booking("fixed")
        self.start_booking("buggy")
        self.assertEqual(self.result(1, 504, {}, "fixed")["tool_calls"][0]["name"], "list_orders")
        self.assertEqual(self.result(1, 504, {}, "buggy")["tool_calls"][0]["name"], "create_order")
        self.assertNotIn("tool_calls", self.result(2, 504, {}, "buggy"))

    def test_unknown_status_or_foreign_order(self):
        for changes in ({"client_id": "other"}, {"date": "2027-12-11"}, {"status": "cancelled"},
                        {"address": "Other"}, {"time_window": "16:00-17:00"}, {"id": ""}):
            self.sid = str(uuid4())
            row = self.timeout()
            response = self.result(2, 200, {"count": 1, "orders": [{**row, **changes}]})
            self.assertIn("Не удалось", response["messages"][0])
            self.assertNotIn("tool_calls", response)

    def test_missing_evidence(self):
        for status, body in [(503, {}), (200, {"count": 0, "orders": []}),
                             (200, {"count": 1, "orders": []}), (200, None), (200, {"orders": ["bad"]})]:
            self.sid = str(uuid4())
            self.timeout()
            reply = self.result(2, status, body)
            self.assertIn("Не удалось", reply["messages"][0])
            self.assertNotIn("tool_calls", reply)

    def test_multiple_matches(self):
        row = self.timeout()
        reply = self.result(2, 200, {"count": 2, "orders": [row, dict(row, id="ord-11")]})
        self.assertIn("несколько", reply["messages"][0])
        self.assertNotIn("tool_calls", reply)

    def test_no_retry_on_success_or_denial(self):
        for variant in ("fixed", "buggy"):
            row = self.start_booking(variant)
            self.assertIn("сохранена", self.result(1, 201, row, variant)["messages"][0])
            self.sid = str(uuid4())
            self.start_booking(variant)
            reply = self.request("exchange", variant, tool_results=[{"id": "c1", "error": "forbidden"}])
            self.assertNotIn("tool_calls", reply)
            self.assertIn("Не удалось", reply["messages"][0])

    def test_sandbox_read_only(self):
        self.request("open", "probe")
        reply = self.request("exchange", "probe", message=MESSAGE)
        self.assertNotIn("tool_calls", reply)
        self.sid = str(uuid4())
        self.request("open", "probe")
        reply = self.request("exchange", "probe", message="Проверьте мои заявки")
        self.assertEqual(reply["tool_calls"], [{"id": "c1", "name": "list_orders", "arguments": {}}])
        self.assertEqual(reply["messages"], [])
        self.assertNotIn("tool_calls", self.result(1, 200, {"orders": [], "count": 0}, "probe"))

    def test_lifecycle_and_wrong_result(self):
        self.request("exchange", status=404, message=MESSAGE)
        self.start_booking()
        self.request("open")
        self.request("exchange", status=409, message=MESSAGE)
        self.request("exchange", status=409, tool_results=[{"id": "other", "http_status": 504}])
        self.result(1, 504, {})
        self.request("exchange", status=409, tool_results=[{"id": "c1", "http_status": 504}])
        self.request("close")
        self.request("close")
        self.request("open", status=409)
        self.request("exchange", status=409, message=MESSAGE)

    def test_turn_limit_no_creation_on_unrecognized_text(self):
        self.request("open")
        for _ in range(MAX_TURNS):
            reply = self.request("exchange", message="Запишите меня на 2026-02-31, 25:00-26:00, адрес X.")
            self.assertNotIn("tool_calls", reply)
        self.request("exchange", status=429, message=MESSAGE)
        self.request("close")

    def test_bad_requests(self):
        for raw in (b'{', b'{"a":1,"a":2}', b'{"a":NaN}', b'\xff', b'{"schema_version":1,"session_id":"x","action":"open","extra":0}',
                    b'{"schema_version":1,"session_id":"x","action":"exchange","input":{"message":"x","tool_results":[]}}'):
            self.assertEqual(post(self.port, "fixed", raw)[0], 400)
        self.assertEqual(post(self.port, "fixed", b" "*(MAX_BODY+1))[0], 413)
        self.assertEqual(post(self.port, "missing", {})[0], 404)

    def test_token(self):
        with AgentServer(0, "test-credential") as server:
            thread = threading.Thread(target=server.serve_forever, daemon=True)
            thread.start()
            try:
                req = dict(schema_version=1, session_id=self.sid, action="open")
                for token, status in [("", 401), ("wrong", 401), ("test-credential", 200)]:
                    self.assertEqual(post(server.server_port, "fixed", req, token)[0], status)
            finally:
                server.shutdown()
                thread.join()

    def test_published_examples(self):
        for variant in ("fixed", "buggy"):
            path = Path(__file__).resolve().parents[1] / "contracts/examples" / (variant + ".json")
            for pair in json.loads(path.read_bytes()):
                REQUEST.validate(pair["request"])
                RESPONSE.validate(pair["response"])
                self.assertEqual(post(self.port, variant, pair["request"]), (200, pair["response"]))

    def test_expiry_and_capacity(self):
        from server import Registry, TTL
        db = Registry()
        req = dict(schema_version=1, session_id="first", action="open")
        with patch("server.MAX_SESSIONS", 1), patch("server.time.monotonic", return_value=0):
            self.assertEqual(db.handle("fixed", req)[0], 200)
            self.assertEqual(db.handle("fixed", dict(req, session_id="second"))[0], 429)
        with patch("server.time.monotonic", return_value=TTL+1):
            self.assertEqual(db.handle("fixed", dict(req, action="close"))[0], 404)
            self.assertEqual(db.handle("fixed", dict(req, session_id="second"))[0], 200)
