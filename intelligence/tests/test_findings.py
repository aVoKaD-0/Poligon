from copy import deepcopy
from pathlib import Path
import unittest
from uuid import uuid4

import grpc

from poligon_intelligence.findings import explain_findings, COUNT, DUPLICATE
from poligon_intelligence.models import dumps, loads
from poligon_intelligence.tester_service import LocalTask, Rejection, decode

FIXTURE = Path(__file__).resolve().parents[1] / "contracts/fixtures/tester/ExplainFindingsInput.json"


def sample(original, count, run=None):
    row = deepcopy(original)
    a = row["assessment"]
    a.update(run_id=run or str(uuid4()), session_id=str(uuid4()), evaluation_id=str(uuid4()),
             verdict="pass" if count == 1 else "fail")
    row["session_id"] = a["session_id"]
    a["completeness"]["category"] = "success" if count == 1 else "agent_defect"
    artifacts = {}
    for check in a["assertions"]:
        for ref in check["evidence"]:
            ref["artifact_id"] = artifacts.setdefault(ref["artifact_id"], str(uuid4()))
        if check["rule_id"] in (COUNT, DUPLICATE):
            check["actual"] = count if check["rule_id"] == COUNT else count <= 1
            check["status"] = "pass" if check["expected"] == check["actual"] else "fail"
    row["evidence"] = [dict(artifact_id=value, kind=kind, mime="application/json",
                            sha256=str(i) * 64, size_bytes="100") for i, (value, kind) in enumerate(
                                zip(artifacts.values(), ["environment_snapshot", "environment_audit"]))]
    return row


class FindingsTests(unittest.TestCase):
    def setUp(self):
        self.data = loads(FIXTURE.read_bytes())
        self.original = self.data["current"][0]
        self.task = LocalTask(self.original["assessment"]["project_id"], str(uuid4()), 0, lambda: None)
        self.row = sample(self.original, 2)
        self.data["current"] = [self.row]
        self.a = self.row["assessment"]

    def report(self):
        payload = decode(dumps(self.data).encode(), "ExplainFindingsInput")
        out = explain_findings(payload, self.task)
        return decode(dumps(out).encode(), "ExplainFindingsOutput")

    def test_published_input_missing_evidence(self):
        self.data["current"] = [self.original]
        report = self.report()
        self.assertTrue(report["limitations"])
        self.assertEqual(report["findings"], [])

    def test_duplicate_and_retest(self):
        before = deepcopy(self.data)
        report = self.report()
        self.assertEqual(report, self.report())
        self.assertEqual(self.data, before)
        self.assertEqual(len(report["findings"]), 1)
        finding = report["findings"][0]
        self.assertEqual(finding["requirement"], "REQ-1")
        self.assertEqual(finding["severity"], "critical")
        self.assertIn("— 2", finding["actual"])
        self.assertIn("Возможно", finding["hypothesis"])
        self.assertEqual(len(finding["evidence"]), 2)
        self.assertEqual(finding["evidence"][0]["sha256"], self.row["evidence"][0]["sha256"])
        self.assertEqual(finding["evidence"][0]["locator"], "/orders")
        self.assertEqual(report["proposed_cases"][0]["state"], "blocked")
        self.assertIn("504", report["proposed_cases"][0]["goal"])

    def test_same_failure_grouped(self):
        self.data["current"].append(sample(self.original, 2, self.a["run_id"]))
        report = self.report()
        self.assertEqual(len(report["findings"]), 1)
        self.assertIn("2 из 2", report["findings"][0]["actual"])

    def test_compare(self):
        for old, new, field in [(2, 1, "fixed"), (1, 2, "regressions")]:
            self.data.update(current=[sample(self.original, new)], baseline=[sample(self.original, old)])
            self.assertEqual(self.report()[field], ["CASE-1"])

    def test_evaluator_change(self):
        self.data["baseline"] = [sample(self.original, 1)]
        self.a["evaluator_version_id"] = str(uuid4())
        self.assertFalse(self.report()["regressions"])

    def test_unstable(self):
        self.data["current"].append(sample(self.original, 1, self.a["run_id"]))
        run = str(uuid4())
        self.data["baseline"] = [sample(self.original, 1, run) for _ in range(2)]
        report = self.report()
        self.assertFalse(report["regressions"])
        self.assertIn("нестабильны", dumps(report["limitations"]))

    def test_new_and_missing(self):
        old = sample(self.original, 2)
        old["case_key"] = "OLD"
        self.data["baseline"] = [old]
        report = self.report()
        self.assertEqual(report["fixed"] + report["regressions"], [])
        self.assertIn("OLD", dumps(report["limitations"]))

    def test_foreign_project(self):
        self.a["project_id"] = str(uuid4())
        with self.assertRaises(Rejection) as exc:
            self.report()
        self.assertEqual(exc.exception.code, grpc.StatusCode.PERMISSION_DENIED)

    def test_case_and_session_scope(self):
        for key in ("case_key", "session_id"):
            old = self.row[key]
            self.row[key] = str(uuid4())
            with self.assertRaises(Rejection):
                self.report()
            self.row[key] = old

    def test_no_blame(self):
        for field, value in [("simulation_validity", "invalid"), ("simulation_validity", "unknown"),
                             ("verdict", "pass"), ("verdict", "inconclusive"),
                             ("completeness", {"category": "infrastructure_error"}), ("assertions", [])]:
            old = self.a[field]
            self.a[field] = value
            report = self.report()
            self.assertEqual(report["findings"], [])
            self.assertTrue(report["limitations"])
            self.a[field] = old

    def test_foreign_artifact_and_duplicate_session(self):
        self.row["evidence"][0]["artifact_id"] = str(uuid4())
        self.assertFalse(self.report()["findings"])
        self.data["current"].append(deepcopy(self.row))
        with self.assertRaises(Rejection):
            self.report()

    def test_no_raw_values(self):
        for check in self.a["assertions"]:
            if check["rule_id"] == "booking.address.v1":
                check.update(status="fail", actual=["PRIVATE_ADDRESS"], reason="PRIVATE_SECRET")
        self.assertNotIn("PRIVATE", dumps(self.report()))

    def test_advisory_failure(self):
        row = sample(self.original, 1)
        self.data["current"] = [row]
        row["assessment"]["assertions"][-1]["status"] = "fail"
        self.assertFalse(self.report()["findings"])

    def test_inconsistent_status(self):
        check = next(c for c in self.a["assertions"] if c["rule_id"] == DUPLICATE)
        check["actual"] = True
        self.assertFalse(self.report()["findings"])

    def test_missing_audit_reference(self):
        check = next(c for c in self.a["assertions"] if c["rule_id"] == COUNT)
        check["evidence"].pop()
        self.assertFalse(self.report()["findings"])

    def test_missing_booking_is_not_duplicate(self):
        self.data["current"] = [sample(self.original, 0)]
        finding = self.report()["findings"][0]
        self.assertNotIn("hypothesis", finding)
        self.assertIn("сохранённой", finding["recommendation"])

    def test_cancel(self):
        def stop():
            raise InterruptedError()
        self.task = LocalTask(self.task.project_id, self.task.job_id, 0, stop)
        with self.assertRaises(InterruptedError):
            self.report()
