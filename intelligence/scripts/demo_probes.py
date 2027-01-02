"""Print discovery drafts only. Never connect to a bot."""
from uuid import uuid4

from demo_analyzer import ROOT
from poligon_intelligence.models import loads
from poligon_intelligence.planner import propose_probes, validate_plan
from poligon_intelligence.tester_service import LocalTask


def main():
    data = loads((ROOT / "contracts/fixtures/tester/ProposeProbesInput.json").read_bytes())
    task = LocalTask(str(uuid4()), str(uuid4()), 0, lambda: None)
    for title in ("Без журнала", "С журналом вызовов"):
        plan = propose_probes(data, task)
        review = validate_plan(dict(profile=data["profile"], capabilities=data["capabilities"], plan=plan), task)
        print(title, "—", len(review["ready"]), "готовых предложений")
        for case in plan["cases"]:
            if case["state"] == "blocked":
                print(case["reason"])
                continue
            definition = case["definition"]
            print(case["goal"], case["risk"])
            print(definition["client_known_facts"]["intelligence_scenario"]["steps"][0]["utterances"][0])
            print(case["tools"], definition["limits"], case["expected"])
        data["capabilities"]["evidence"].append("tool_calls")
    print("Тариф неизвестен. Запросов боту не было.")


if __name__ == "__main__":
    main()
