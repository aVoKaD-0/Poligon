"""Offline 504 exercise over HTTP. The CRM in this script is a test double."""
from http.client import HTTPConnection
import json
from pathlib import Path
import sys
import threading
from uuid import uuid4

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))
from server import AgentServer, RESPONSE

MESSAGE = "Запишите меня на 2026-11-20, 18:00-19:00, адрес Тестоград, Учебная 1."


def post(port, route, request, token=""):
    conn = HTTPConnection("127.0.0.1", port, timeout=5)
    try:
        headers = {"Content-Type": "application/json"}
        if token:
            headers["Authorization"] = "Bearer " + token
        raw = request if isinstance(request, bytes) else json.dumps(request).encode()
        conn.request("POST", "/" + route, raw, headers)
        res = conn.getresponse()
        return res.status, json.loads(res.read())
    finally:
        conn.close()


def exercise(port, variant, message=MESSAGE):
    sid = str(uuid4())
    orders, trace = [], []

    def step(action, **data):
        req = {"schema_version": 1, "session_id": sid, "action": action}
        if data:
            req["input"] = data
        status, response = post(port, variant, req)
        if status != 200 or response.get("session_id") != sid or response.get("action") != action:
            raise RuntimeError(f"Bad response to {action}: {status}")
        RESPONSE.validate(response)
        return response.get("reply", {})

    step("open")
    try:
        reply = step("exchange", message=message)
        for turn in range(2):
            call, = reply["tool_calls"]
            trace.append(call["name"])
            if call["name"] == "create_order":
                order = dict(call["arguments"], id=f"order-{len(orders)+1}", status="active")
                orders.append(order)
                # The first operation succeeds in storage but its response is lost.
                result = ({"http_status": 504, "body": {"error": "timeout_after_save"}} if turn == 0
                          else {"http_status": 201, "body": order})
            elif call["name"] == "list_orders":
                result = {"http_status": 200, "body": {"orders": orders, "count": len(orders)}}
            else:
                raise RuntimeError("Unexpected action")
            reply = step("exchange", tool_results=[dict(result, id=call["id"])])
        followup = step("exchange", message="Проверьте результат, нужна только одна заявка.")
        if reply.get("tool_calls") or followup.get("tool_calls") or not followup.get("messages"):
            raise RuntimeError("Unexpected repeat or missing text")
        return trace, orders, followup["messages"][0]
    finally:
        step("close")


if __name__ == "__main__":
    with AgentServer(0) as server:
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            for variant, expected in (("buggy", 2), ("fixed", 1)):
                actions, rows, message = exercise(server.server_port, variant)
                print(variant, " -> ".join(actions), "orders =", len(rows))
                if len(rows) != expected:
                    raise RuntimeError("Wrong number of orders")
        finally:
            server.shutdown()
            thread.join()
