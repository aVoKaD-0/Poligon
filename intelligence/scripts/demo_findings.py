"""Show a synthetic duplicate, a repeat after a fix and missing evidence."""
from copy import deepcopy
from pathlib import Path
from uuid import uuid4

from poligon_intelligence.findings import COUNT, explain_findings
from poligon_intelligence.models import dumps, loads
from poligon_intelligence.tester_service import LocalTask, decode


def measurement(source, count):
    row = deepcopy(source)
    assessment = row["assessment"]
    row["session_id"] = str(uuid4())
    assessment.update(session_id=row["session_id"], evaluation_id=str(uuid4()), run_id=str(uuid4()),
                      verdict="pass" if count == 1 else "fail", completeness={"environment": True, "audit": True})
    check = next(c for c in assessment["assertions"] if c["rule_id"] == COUNT)
    assessment["assertions"] = [check]
    check.update(actual=count, status=assessment["verdict"], reason="Синтетический пример")
    for i, ref in enumerate(check["evidence"]):
        ref["artifact_id"] = str(uuid4())
        kind = "environment_snapshot" if ref["json_pointer"] == "/orders" else "environment_audit"
        row["evidence"].append(dict(artifact_id=ref["artifact_id"], kind=kind, mime="application/json",
                                    sha256=str(i) * 64, size_bytes="100"))
    return row


def main():
    directory = Path(__file__).resolve().parents[1] / "contracts/fixtures/tester"
    data = loads((directory / "ExplainFindingsInput.json").read_bytes())
    original = data["current"][0]
    task = LocalTask(original["assessment"]["project_id"], str(uuid4()), 0, lambda: None)

    def report():
        payload = decode(dumps(data).encode(), "ExplainFindingsInput")
        return decode(dumps(explain_findings(payload, task)).encode(), "ExplainFindingsOutput")

    print("Учебный пример без зарегистрированных материалов")
    print(*report()["limitations"])
    print("\nПредположим, после сбоя появились две заявки")
    data["current"] = [measurement(original, 2)]
    out = report()
    finding = out["findings"][0]
    for field in ("expected", "actual", "hypothesis", "recommendation"):
        print(finding[field])
    print("Повторная проверка —", out["proposed_cases"][0]["goal"])
    data.update(baseline=data["current"], current=[measurement(original, 1)])
    print("\nПри одной заявке в повторном запуске исправлено", report()["fixed"])


if __name__ == "__main__":
    main()
