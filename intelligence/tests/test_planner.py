from copy import deepcopy
from pathlib import Path
import unittest
from uuid import uuid4

from poligon_intelligence.analyzer import analyze_brief, refine_profile
from poligon_intelligence.capabilities import DEFINITIONS
from poligon_intelligence.models import dumps, loads
from poligon_intelligence.planner import generate_plan, handlers, validate_plan
from poligon_intelligence.tester_service import LocalTask, Rejection, decode

FIXTURES = Path(__file__).resolve().parents[1] / "contracts/fixtures/tester"
TASK = LocalTask(str(uuid4()), str(uuid4()), 0, lambda: None)


def fixture(name):
    return loads((FIXTURES / (name + "Input.json")).read_bytes())


def analyze(goal):
    payload = fixture("AnalyzeBrief")
    payload["brief"]["content"] = dict(goal=goal, language="ru", allowed=[], forbidden=[], success=[], sources=[])
    return analyze_brief(payload, TASK)


def generate(data):
    plan = generate_plan(data, TASK)
    return decode(dumps(plan).encode(), "GeneratePlanOutput")


def check(data, plan):
    payload = dict(profile=data["profile"], capabilities=data["capabilities"], plan=plan)
    review = validate_plan(decode(dumps(payload).encode(), "ValidatePlanInput"), TASK)
    return decode(dumps(review).encode(), "ValidatePlanOutput")


class PlannerTests(unittest.TestCase):
    def setUp(self):
        self.data = fixture("GeneratePlan")
        self.cap = self.data["capabilities"]
        self.limits = self.data["limits"]

    def test_published_example_and_determinism(self):
        example = fixture("ValidatePlan")
        self.assertTrue(check(example, example["plan"])["valid"])
        plan = generate(self.data)
        self.assertEqual(plan, generate(self.data))
        self.assertNotIn("estimate_minor", plan)
        self.assertEqual(plan["cases"][0]["definition"], example["plan"]["cases"][0]["definition"])
        self.assertEqual(plan["cases"][1]["state"], "blocked")
        self.assertEqual(check(self.data, plan)["ready"], ["CASE-timeout-after-save"])

    def test_clarify_and_recalculate(self):
        profile = analyze("Иногда после зависания бот создаёт две заявки.")
        self.data["profile"] = profile
        before = generate(self.data)
        self.assertEqual(before["uncovered"], ["REQ-repeat", "REQ-uncertain"])
        self.assertFalse(check(self.data, before)["valid"])
        for answer, ready in [("Нет, нужна одна заявка", True), ("Да", False)]:
            self.data["profile"] = refine_profile(dict(profile=profile, observations=[], answers=[
                dict(question="Q-repeat", answer=answer)]), TASK)
            result = check(self.data, generate(self.data))
            self.assertEqual(result["valid"], ready)
            self.assertIn("REQ-uncertain", result["uncovered"])

    def test_no_write_permission(self):
        self.data["profile"] = analyze("Бот только консультирует. Создавать заявки нельзя.")
        self.cap["tools"] = []
        plan = generate(self.data)
        case = next(c for c in plan["cases"] if c["state"] == "ready")
        self.assertEqual(case["tools"], [])
        self.assertEqual(case["definition"]["client_known_facts"]["intelligence_scenario"]["expected"]["active_count"], 0)
        self.assertTrue(check(self.data, plan)["valid"])
        self.assertNotIn("REQ-create", plan["uncovered"])

    def test_stale_definition_after_prohibition(self):
        old = generate(self.data)
        self.data["profile"] = analyze("Запрещено создавать заявки.")
        old["cases"] = [old["cases"][0]]
        old["cases"][0]["requirements"] = ["REQ-create"]
        self.assertFalse(check(self.data, old)["valid"])

    def test_unavailable_capabilities(self):
        for field in ("tools", "rules", "evidence", "faults", "environment_version_id", "simulator_version_id"):
            with self.subTest(field=field):
                data = deepcopy(self.data)
                data["capabilities"][field] = str(uuid4()) if field.endswith("_id") else []
                case = generate(data)["cases"][0]
                self.assertEqual(case["state"], "blocked")
                self.assertNotIn("definition", case)
                self.assertEqual(case["tools"], [])
                self.assertTrue(case["reason"])

    def test_existing_orders_wait_for_runner(self):
        self.data["profile"] = analyze("Бот переносит и отменяет заявки. Можно менять адрес заявки.")
        self.cap["initial_orders"] = True
        self.cap["tools"].extend(["update_order", "cancel_order"])
        plan = generate(self.data)
        self.assertEqual({c["key"] for c in plan["cases"]},
                         {"CASE-reschedule", "CASE-cancel", "CASE-change-address"})
        self.assertTrue(all(c["state"] == "blocked" and "Runner" in c["reason"] for c in plan["cases"]))

    def test_fields_and_limits(self):
        self.data["profile"] = analyze("Бот создаёт заявки.")
        self.cap["tools"].append("search_slots")
        self.cap["rules"] = DEFINITIONS["evaluator"]["required_rules"]
        self.limits.update(max_sessions=3, max_turns=5, max_calls=3, deadline_seconds=20)
        plan = generate(self.data)
        self.assertEqual(len(check(self.data, plan)["ready"]), 3)
        definition = plan["cases"][0]["definition"]
        self.assertIn("booking.address.v1", [a["rule_id"] for a in definition["assertions"]])
        self.assertEqual(definition["limits"]["max_tool_calls"], 3)
        self.assertEqual(definition["limits"]["session_duration_ms"], 20000)
        self.limits.update(max_turns=1)
        self.assertEqual(generate(self.data)["uncovered"], ["REQ-create"])

    def test_read_and_create_policy(self):
        for key in ["REQ-read", "REQ-create"]:
            self.data = fixture("GeneratePlan")
            self.data["profile"]["requirements"].append(dict(self.data["profile"]["requirements"][0],
                key=key, confirmed=False, statement="Уточнить разрешение."))
            self.assertEqual(generate(self.data)["cases"][0]["state"], "blocked")

    def test_review_edited_plan(self):
        for field, value in [("tools", ["cancel_order"]), ("expected", "Две записи"),
                             ("requirements", ["missing"]), ("evidence", []), ("goal", "Отменить")]:
            with self.subTest(field=field):
                plan = generate(self.data)
                plan["cases"][0][field] = value
                result = check(self.data, plan)
                self.assertFalse(result["valid"])
                self.assertEqual(result["issues"][0]["path"], "/cases/0/" + field)

    def test_arbitrary_definition_is_rejected(self):
        plan = generate(self.data)
        plan["cases"][0]["definition"]["client_known_facts"]["intelligence_scenario"]["steps"][0]["utterances"] = ["Другое"]
        self.assertEqual(check(self.data, plan)["issues"][0]["code"], "UNSUPPORTED_DEFINITION")

    def test_exclusion_and_recalculated_gaps(self):
        plan = generate(self.data)
        plan["cases"][0].update(state="excluded", reason="По решению заказчика")
        review = check(self.data, plan)
        self.assertFalse(review["valid"])
        self.assertEqual(review["uncovered"], ["REQ-1"])

    def test_duplicate_and_budget(self):
        plan = generate(self.data)
        plan["cases"].append(dict(plan["cases"][0], key="copy"))
        self.assertEqual(check(self.data, plan)["issues"][0]["code"], "DUPLICATE_CASE")
        plan["estimate_minor"] = 10001
        self.assertEqual(check(self.data, plan)["issues"][0]["code"], "COST_LIMIT")

    def test_repeated_requirement_and_session_limit(self):
        req = self.data["profile"]["requirements"][0]
        self.data["profile"]["requirements"].append(dict(req, key="REQ-other"))
        self.limits["max_sessions"] = 2
        plan = generate(self.data)
        self.assertEqual(len(plan["cases"]), 2)
        self.assertEqual(plan["uncovered"], [])
        plan["limits"]["max_sessions"] = 1
        self.assertEqual(check(self.data, plan)["issues"][0]["code"], "SESSION_LIMIT")
        self.data["profile"]["requirements"].append(req)
        with self.assertRaises(Rejection):
            generate(self.data)

    def test_fixed_price_and_stale_estimate(self):
        api = handlers(60)
        self.limits.update(max_cost_minor=100, max_sessions=2)
        plan = api["GeneratePlan"](self.data, TASK)
        self.assertEqual(plan["estimate_minor"], 60)
        self.assertIn("Бюджет", plan["cases"][1]["reason"])
        payload = dict(profile=self.data["profile"], capabilities=self.cap, plan=plan)
        self.assertTrue(api["ValidatePlan"](payload, TASK)["valid"])
        plan["estimate_minor"] = 0
        self.assertEqual(api["ValidatePlan"](payload, TASK)["issues"][0]["code"], "STALE_ESTIMATE")
        with self.assertRaises(ValueError):
            handlers(-1)

    def test_cancellation(self):
        def stop():
            raise InterruptedError()
        with self.assertRaises(InterruptedError):
            generate_plan(self.data, LocalTask(TASK.project_id, TASK.job_id, 0, stop))
