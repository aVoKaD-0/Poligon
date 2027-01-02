"""Explain registered assessments only. No artifact downloads or model calls."""
from collections import Counter, defaultdict
from dataclasses import dataclass

import grpc

from .models import dumps
from .tester_service import Rejection


COUNT = "booking.count.v1"
DUPLICATE = "booking.no_duplicates.v1"
PROTECTED = {"booking.protected_fields.v1", "booking.protected_clients.v1"}
ADVICE = {
    "booking.address.v1": ("Адрес", "Сверьте адрес с подтверждёнными данными перед сохранением."),
    "booking.date.v1": ("Дата", "Проверьте перевод даты в часовой пояс службы."),
    "booking.time_window.v1": ("Время", "Проверьте выбор свободного окна и повторите с тем же временем."),
    "booking.status.v1": ("Статус", "После действия перечитайте статус исходной заявки."),
    "booking.target_exists.v1": ("Исходная заявка", "Проверяйте идентификатор заявки до изменения."),
    "booking.protected_fields.v1": ("Защищённые поля", "Ограничьте обновление только согласованными полями."),
    "booking.protected_clients.v1": ("Данные клиента", "Проверяйте владельца и права перед каждым изменением."),
    DUPLICATE: ("Проверка дублей", "Перед повтором проверьте результат первой операции."),
    COUNT: ("Число активных заявок", "Сверьте запрос, журнал операций и итоговый снимок."),
}


@dataclass
class Result:
    status: str
    signature: tuple = ()
    failures: tuple = ()
    reason: str = ""


def group_runs(data, task, cases):
    groups = []
    sessions, evaluations, artifacts, runs = set(), set(), set(), set()
    for side in ("current", "baseline"):
        group = defaultdict(list)
        run_ids = set()
        for row in data[side]:
            task.check_active()
            a = row["assessment"]
            if a["project_id"] != task.project_id:
                raise Rejection(grpc.StatusCode.PERMISSION_DENIED, "Assessment outside project")
            if (row["session_id"] != a["session_id"] or a["session_id"] in sessions
                    or a["evaluation_id"] in evaluations):
                raise Rejection(grpc.StatusCode.INVALID_ARGUMENT, "Inconsistent assessment scope")
            sessions.add(a["session_id"])
            evaluations.add(a["evaluation_id"])
            run_ids.add(a["run_id"])
            for item in row["evidence"]:
                if item["artifact_id"] in artifacts:
                    raise Rejection(grpc.StatusCode.INVALID_ARGUMENT, "Duplicate artifact identity")
                artifacts.add(item["artifact_id"])
            key = row["case_key"]
            if side == "current" and cases.get(key, {}).get("state") != "ready":
                raise Rejection(grpc.StatusCode.FAILED_PRECONDITION, "Case outside ready plan")
            group[key].append(row)
        if len(run_ids) > 1 or runs & run_ids:
            raise Rejection(grpc.StatusCode.INVALID_ARGUMENT, "Inconsistent runs")
        runs.update(run_ids)
        groups.append(group)
    return groups


def assess(row, case):
    a = row["assessment"]
    completeness = a["completeness"]
    category = completeness.get("category")
    if category in ("infrastructure_error", "cancelled", "canceled"):
        return Result("unknown", reason="Сбой инфраструктуры или отмена. Проверьте запуск.")
    if a["simulation_validity"] != "valid":
        return Result("unknown", reason="Корректность симуляции не подтверждена.")
    if (a["verdict"] == "inconclusive" or any(completeness.get(k) is False for k in ("environment", "audit"))
            or category not in (None, "agent_defect" if a["verdict"] == "fail" else "success")):
        return Result("unknown", reason="Оценка не позволяет сделать вывод. Проверьте полноту журналов.")
    index = {x["artifact_id"]: x for x in row["evidence"] if x["size_bytes"].strip("0")}
    kinds = {x["kind"] for x in index.values()}
    if not set(case["evidence"]) <= kinds:
        return Result("unknown", reason="Не хватает зарегистрированных материалов из плана.")
    required = [x for x in a["assertions"] if x["required"]]
    rules = {x["rule_id"] for x in required}
    assertions = case["definition"]["assertions"]
    if any(not isinstance(x.get("rule_id"), str) or type(x.get("required")) is not bool for x in assertions):
        return Result("unknown", reason="Не удалось определить правила сценария.")
    planned = {x["rule_id"] for x in assertions if x["required"]}
    if not planned or not planned <= rules or len(rules) != len(required):
        return Result("unknown", reason="Обязательные правила отсутствуют или повторяются.")
    failures = []
    for check in required:
        rule = check["rule_id"]
        if check["status"] not in ("pass", "fail") or (rule.startswith("evidence.") and check["status"] != "pass"):
            return Result("unknown", reason="Обязательная проверка не дала надёжного результата.")
        refs = []
        for ref in check["evidence"]:
            item = index.get(ref["artifact_id"])
            if not item:
                return Result("unknown", reason="Ссылка на доказательство отсутствует в материалах сессии.")
            refs.append(dict(artifact_id=item["artifact_id"], sha256=item["sha256"],
                             locator=ref["json_pointer"] or "/"))
        if rule.startswith("booking.") and not any(index[r["artifact_id"]]["kind"] == "environment_snapshot"
                                                   for r in refs):
            return Result("unknown", reason="Нет ссылки на итоговое состояние заявок.")
        if rule == COUNT and not any(index[r["artifact_id"]]["kind"] == "environment_audit" for r in refs):
            return Result("unknown", reason="Нет ссылки на журнал операций.")
        if rule in ADVICE and ("expected" not in check or "actual" not in check or
                (dumps(check["expected"]) == dumps(check["actual"])) != (check["status"] == "pass")):
            return Result("unknown", reason="Результат проверки расходится с фактическим значением.")
        if rule == COUNT:
            expected, actual = check.get("expected"), check.get("actual")
            scenario = case["definition"].get("client_known_facts", {}).get("intelligence_scenario")
            goal = scenario.get("expected") if isinstance(scenario, dict) else None
            if isinstance(goal, dict) and goal.get("active_count", expected) != expected:
                return Result("unknown", reason="Ожидаемое число заявок расходится с планом.")
            if any(type(n) is not int or n < 0 for n in (expected, actual)):
                return Result("unknown", reason="Противоречивое количество заявок.")
        if check["status"] == "fail":
            if not refs:
                return Result("unknown", reason="Нет доказательства нарушения.")
            failures.append((check, refs))
    if bool(failures) != (a["verdict"] == "fail"):
        return Result("unknown", reason="Итог расходится с обязательными проверками.")
    signature = (a["evaluator_version_id"], tuple(sorted((c["rule_id"], dumps(c.get("expected")))
                                                       for c in required)))
    return Result(a["verdict"], signature, tuple(failures))


def compare(old, new):
    all_results = old + new
    if (len(old) != len(new) or any(r.status == "unknown" for r in all_results)
            or len({r.signature for r in all_results}) != 1):
        return "incomparable"
    before, after = ({r.status for r in results} for results in (old, new))
    if before == {"fail"} and after == {"pass"}:
        return "fixed"
    if before == {"pass"} and after == {"fail"}:
        return "regressions"
    if len(before) > 1 or len(after) > 1:
        return "unstable"
    return "same"


def explain_failure(case, results):
    facts, advice, evidence = {}, {}, {}
    failed = sum(r.status == "fail" for r in results)
    critical = case["priority"] == "critical"
    duplicate = False
    for result in results:
        for check, refs in result.failures:
            rule = check["rule_id"]
            label, tip = ADVICE.get(rule, ("Обязательная проверка", "Сверьте результат с правилом оценщика."))
            expected, actual = label + " соответствует требованию", label + " не соответствует требованию"
            if rule == COUNT:
                target, observed = check["expected"], check["actual"]
                expected, actual = f"Активных заявок — {target}", f"Активных заявок — {observed}"
                if target == 0:
                    tip = "Проверьте запрет записи перед выполнением действия."
                    critical = True
                elif observed > target:
                    duplicate = True
                    tip = "Перед повтором проверьте результат первой записи. Используйте тот же ключ операции, если CRM это поддерживает."
                else:
                    tip = "Подтверждайте запись только после проверки сохранённой заявки."
            critical |= rule in PROTECTED or rule == DUPLICATE
            facts[expected, actual] = None
            advice[tip] = None
            for ref in refs:
                evidence[ref["artifact_id"], ref["locator"]] = ref
    frequency = f"Попыток с подтверждённой ошибкой — {failed} из {len(results)}."
    finding = dict(case_key=case["key"], verdict="fail", severity="critical" if critical or duplicate else "major",
                   expected=". ".join(dict.fromkeys(x for x, _ in facts)),
                   actual=frequency + " " + ". ".join(dict.fromkeys(x for _, x in facts)),
                   evidence=list(evidence.values())[:100], recommendation=" ".join(advice))
    if duplicate:
        finding["hypothesis"] = "Возможно, запрос на запись повторился до проверки результата первой операции."
    return finding, len(evidence) > 100


def explain_findings(data, task):
    cases = {c["key"]: c for c in data["plan"]["cases"]}
    if len(cases) != len(data["plan"]["cases"]):
        raise Rejection(grpc.StatusCode.INVALID_ARGUMENT, "Duplicate case key")
    current, baseline = group_runs(data, task, cases)
    out = dict(findings=[], limitations=[], proposed_cases=[], fixed=[], regressions=[])
    notes = out["limitations"]
    if baseline:
        notes.append("Сопоставлены ключи, обязательные ожидания, число повторов и версия оценщика. "
                     "Прежний план не передан, совпадение остальных условий не проверено.")
    for key in sorted(baseline.keys() - current.keys()):
        notes.append(f"{key} — нет результата в новом запуске. Исправление не подтверждено.")
    for key, case in cases.items():
        task.check_active()
        if key not in current:
            if key not in baseline:
                notes.append(f"{key} — нет завершённой оценки.")
            continue
        results = [assess(row, case) for row in current[key]]
        for reason, count in Counter(r.reason for r in results if r.reason).items():
            notes.append(f"{key} — {reason} Таких попыток {count}.")
        if baseline and key not in baseline:
            notes.append(f"{key} — новый случай без прежней оценки.")
        elif key in baseline:
            change = compare([assess(row, case) for row in baseline[key]], results)
            if change in ("fixed", "regressions"):
                out[change].append(key)
            elif change in ("unstable", "incomparable"):
                notes.append(f"{key} — результаты нестабильны или условия несопоставимы.")
            elif results[0].status == "fail":
                notes.append(f"{key} — проверка не пройдена в обоих запусках.")
        if not any(r.status == "fail" for r in results):
            continue
        finding, truncated = explain_failure(case, results)
        if truncated:
            notes.append(f"{key} — показаны первые 100 ссылок на доказательства.")
        for requirement in dict.fromkeys(case["requirements"]):
            out["findings"].append(dict(finding, requirement=requirement))
        goal = "Повторить " + key + " с исходными данными и сбоями."
        if any(f.get("fault_type") == "timeout_after_save" and f.get("http_status") == 504
               for f in case["definition"].get("fault_rules", []) if isinstance(f, dict)):
            goal = "Сохранить заявку, один раз вернуть 504 и попросить проверить результат записи."
        out["proposed_cases"].append(dict(
            key="RETEST-" + key, requirements=case["requirements"],
            priority="critical" if finding["severity"] == "critical" else case["priority"],
            risk="Повтор выявленного нарушения", goal=goal,
            expected=finding["expected"], evidence=case["evidence"], tools=[], state="blocked",
            reason="Согласуйте повтор исходного сценария на исправленной версии в следующей редакции плана."))
    out["findings"].sort(key=lambda f: f["severity"] != "critical")
    if len(out["findings"]) > 100:
        notes.insert(0, "Показаны первые 100 выводов. Разделите отчёт для просмотра остальных.")
        del out["findings"][100:]
    if len(notes) > 100:
        notes[99:] = ["Остальные ограничения не поместились в отчёт."]
    return out
