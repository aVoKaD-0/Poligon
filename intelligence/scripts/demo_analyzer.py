"""Print a local analysis and refinement for two synthetic business briefs."""
from pathlib import Path
from uuid import uuid4

from poligon_intelligence.analyzer import HANDLERS
from poligon_intelligence.models import dumps, loads
from poligon_intelligence.tester_service import LocalTask, decode

ROOT = Path(__file__).resolve().parents[1]


def run(method, data):
    task = LocalTask(str(uuid4()), str(uuid4()), 0, lambda: None)
    value = HANDLERS[method](decode(dumps(data).encode(), method + "Input"), task)
    return decode(dumps(value).encode(), method + "Output")


def show(title, profile):
    print("\n" + title)
    for row in profile["requirements"]:
        print(" ", row["key"], row["statement"])
        if row.get("gap"):
            print("   ", row["gap"])
    for q in profile["questions"]:
        print(" ", q["text"], "→", ", ".join(q["blocks"]))
    for line in profile["limitations"]:
        print(" ", line)


def main():
    data = loads((ROOT / "contracts/fixtures/tester/AnalyzeBriefInput.json").read_bytes())
    data["capabilities"]["evidence"].extend(["conversation", "tool_calls"])
    data["brief"]["content"] = dict(goal="Иногда после зависания бот создаёт две заявки.",
                                     language="ru", allowed=[], forbidden=[], success=[], sources=[])
    profile = run("AnalyzeBrief", data)
    show("1. Проблема с повторной записью", profile)
    answers = [{"question": "Q-repeat", "answer": "Нет, должна остаться одна заявка."},
               {"question": "Q-uncertain", "answer": "Сообщить о неопределённости и передать оператору."}]
    refined = run("RefineProfile", dict(profile=profile, answers=answers, observations=[]))
    show("После ответов заказчика", refined)
    data["brief"]["revision"] += 1
    data["brief"]["content"]["goal"] = "Бот только консультирует. Создавать заявки нельзя."
    show("2. Консультации без записи", run("AnalyzeBrief", data))


if __name__ == "__main__":
    main()
