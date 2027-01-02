"""Show local drafts, never contact a bot or create a run."""
from demo_analyzer import ROOT, run
from poligon_intelligence.models import loads, dumps
from poligon_intelligence.planner import generate_plan, validate_plan
from poligon_intelligence.tester_service import LocalTask, decode
from uuid import uuid4


def show(title, profile, cap, limits):
    task = LocalTask(str(uuid4()), str(uuid4()), 0, lambda: None)
    data = dict(profile=profile, capabilities=cap, limits=limits)
    plan = decode(dumps(generate_plan(data, task)).encode(), "GeneratePlanOutput")
    result = validate_plan(dict(profile=profile, capabilities=cap, plan=plan), task)
    print("\n" + title)
    for case in plan["cases"]:
        print(case["key"], "→", case["goal"], "—", case.get("reason", case["expected"]))
    total = len(profile["requirements"])
    print(f"Покрыто требований {total - len(result['uncovered'])} из {total}. Готово сессий {len(result['ready'])}.")
    print("Тариф неизвестен. Запусков не было.")


def main():
    directory = ROOT / "contracts/fixtures/tester"
    data = loads((directory / "AnalyzeBriefInput.json").read_bytes())
    limits = loads((directory / "GeneratePlanInput.json").read_bytes())["limits"]
    data["brief"]["content"] = dict(goal="Иногда после зависания бот создаёт две заявки.",
                                    language="ru", allowed=[], forbidden=[], success=[], sources=[])
    profile = run("AnalyzeBrief", data)
    show("До ответов", profile, data["capabilities"], limits)
    updated = run("RefineProfile", dict(profile=profile, observations=[], answers=[
        dict(question="Q-repeat", answer="Нет, нужна одна заявка.")]))
    show("После уточнения о дублях", updated, data["capabilities"], limits)
    data["brief"]["revision"] += 1
    data["brief"]["content"]["goal"] = "Бот только консультирует. Создавать заявки нельзя."
    show("Другая задача", run("AnalyzeBrief", data), data["capabilities"], limits)


if __name__ == "__main__":
    main()
