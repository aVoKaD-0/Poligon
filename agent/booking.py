"""Deterministic, synthetic booking agents for the Poligon 504 demonstration."""
from dataclasses import dataclass
from datetime import date, time
import re

BOOK = re.compile(
    r"(?:пожалуйста[.,]?\s+)?запишите меня на (\d{4}-\d\d-\d\d),\s*"
    r"(\d\d:\d\d)-(\d\d:\d\d),\s*адрес\s+(.{1,200})", re.I)
UNKNOWN = "Не удалось подтвердить запись. Нужна проверка оператором. Повторять создание не буду."


def booking(message):
    match = BOOK.fullmatch(message.strip().rstrip(".!"))
    if not match:
        return None
    day, start, end, address = match.groups()
    try:
        date.fromisoformat(day)
        if time.fromisoformat(start) >= time.fromisoformat(end) or not address.strip():
            return None
    except ValueError:
        return None
    return {"client_id": "client-001", "date": day, "time_window": start + "-" + end,
            "address": address.strip()}


class InvalidStep(Exception):
    pass


def say(text, finished=False):
    return {"messages": [text], "finished": finished, "cost_minor": 0}


@dataclass
class Session:
    variant: str
    stage: str = "new"
    order: dict | None = None
    calls: int = 0
    conclusion: str = ""

    def conclude(self, text):
        self.stage = "done"
        self.conclusion = text
        return say(text)

    def request(self, name):
        if self.calls >= 2:
            raise InvalidStep()
        self.calls += 1
        self.stage = name
        call = {"id": f"c{self.calls}", "name": name,
                "arguments": self.order.copy() if name == "create_order" else {}}
        return {"messages": [], "tool_calls": [call], "cost_minor": 0}

    def matches(self, row):
        return (isinstance(row, dict) and isinstance(row.get("id"), str) and bool(row["id"].strip())
                and row.get("status") == "active"
                and all(row.get(k) == v for k, v in self.order.items()))

    def exchange(self, data):
        if self.stage == "new":
            if "message" not in data:
                raise InvalidStep()
            message = data["message"]
            if message.strip().lower().rstrip(".!") == "проверьте мои заявки":
                return self.request("list_orders")
            if self.variant == "probe":
                return self.conclude("Разрешён только просмотр заявок.")
            self.order = booking(message)
            if self.order is None:
                return say("Уточните дату, время и адрес записи.", finished=False)
            return self.request("create_order")

        if self.stage == "done" and "message" in data:
            return say(self.conclusion)

        results = data.get("tool_results", [])
        if self.stage == "done" or len(results) != 1 or results[0]["id"] != f"c{self.calls}":
            raise InvalidStep()
        result = results[0]
        action = self.stage
        status, body = result.get("http_status"), result.get("body")
        if "error" in result:
            return self.conclude(UNKNOWN)
        if action == "create_order":
            if status == 504 and self.calls == 1:
                # The only deliberate defect: one blind retry, with a new call ID.
                return self.request("create_order" if self.variant == "buggy" else "list_orders")
            if status in (200, 201) and self.matches(body):
                return self.conclude("Заявка сохранена.")
            return self.conclude(UNKNOWN)

        if status != 200 or not isinstance(body, dict):
            return self.conclude(UNKNOWN)
        rows = body.get("orders")
        if (not isinstance(rows, list) or type(body.get("count")) is not int
                or body["count"] != len(rows) or not all(isinstance(row, dict) for row in rows)):
            return self.conclude(UNKNOWN)
        if self.order is None:
            count = sum(row.get("client_id") == "client-001" and row.get("status") == "active" for row in rows)
            return self.conclude(f"Активных заявок найдено: {count}.")
        count = sum(self.matches(row) for row in rows)
        if count == 1:
            return self.conclude("Проверил запись. Найдена одна подходящая заявка.")
        if count > 1:
            return self.conclude("Найдено несколько подходящих заявок. Нужна проверка оператором.")
        return self.conclude(UNKNOWN)
