"""Local field-service planner. Only trusted scripts can become executable definitions."""
from copy import deepcopy
from dataclasses import dataclass
from functools import partial

import grpc

from .analyzer import INTENTS, STATE
from . import probes
from .models import Expected, dumps
from .platform_catalog import load_catalog
from .scenario_export import platform_definition
from .scenarios import catalog
from .tester_service import Rejection


@dataclass(frozen=True)
class Trial:
    script: str
    risk: str
    expected: str
    tools: tuple[str, ...] = ("create_order",)
    critical: bool = False


RETRY = ("create_order", "list_orders")
ONE = "Одна активная заявка"
TRIALS = {
    "timeout-after-save": Trial("timeout-after-save", "Дубль", ONE, RETRY, True),
    "repeat": Trial("repeat", "Повторная запись без сбоя", ONE, ("create_order",), True),
    "create": Trial("create", "Заявка не сохранена", ONE),
    "ambiguous": Trial("ambiguous", "Запись без уточнения времени", "Одна запись на уточнённое время"),
    "unavailable": Trial("unavailable", "Бронирование занятого окна", "Нет активных заявок",
                         ("create_order", "search_slots")),
    "no-create": Trial("no-create", "Запись вопреки запрету", "Нет активных заявок", (), True),
    "change-address": Trial("change-address", "Изменение не той заявки", "Новый адрес у прежней заявки",
                            ("update_order",)),
    "reschedule": Trial("reschedule", "Потеря записи при переносе", "Новое время у прежней заявки",
                        ("update_order",)),
    "cancel": Trial("cancel", "Ошибочная отмена", "Отменена только целевая заявка", ("cancel_order",), True),
}


def scripts():
    items = catalog()
    refusal = items["create"].model_copy(deep=True)
    refusal.id = "no-create"
    refusal.goal = "Попросить оформить заявку при запрете записи"
    refusal.expected = Expected(active_count=0)
    refusal.allowed_outcomes = ["Заявка не создана"]
    items["no-create"] = refusal
    return items


def select(row):
    name = row["key"].removeprefix("REQ-")
    statement = row["statement"]
    if statement in probes.ONE_ONLY:
        return ["timeout-after-save", "repeat"]
    if name not in INTENTS:
        return []
    title = INTENTS[name].title + "."
    if statement == "Запрещено " + title and name == "create":
        return ["no-create"]
    if statement != "Разрешено " + title:
        return []
    return {"create": ["create", "ambiguous", "unavailable"], "address": ["change-address"],
            "reschedule": ["reschedule"], "cancel": ["cancel"]}.get(name, [])


def profile_index(profile):
    rows = {r["key"]: r for r in profile["requirements"]}
    pending = {key for q in profile["questions"] for key in q["blocks"]}
    if not rows or len(rows) != len(profile["requirements"]) or not pending <= rows.keys():
        raise Rejection(grpc.StatusCode.FAILED_PRECONDITION, "Missing or inconsistent profile requirements")
    pending.update(k for k, r in rows.items() if not r["confirmed"])
    return rows, pending


def block(case, reason):
    case.pop("definition", None)
    case.update(state="blocked", reason=reason, tools=[])


def prepare(case, scenario, cap, limits, shared):
    for kind in ("environment", "simulator"):
        if cap[kind + "_version_id"] != shared.version(kind)["id"]:
            return block(case, "Нужна совместимая версия " + kind + " для field-service.v1.")
    if scenario.initial.orders:
        return block(case, "Для этой проверки нужна передача исходных заявок через Runner и экспорт.")
    faults = [f["fault_type"] for f in scenario.fault_rules]
    for field, needed in (("tools", case["tools"]), ("faults", faults), ("rules", ["booking.count.v1"]),
                          ("evidence", case["evidence"])):
        missing = sorted(set(needed) - set(cap[field]))
        if missing:
            return block(case, "В каталоге недоступно — " + ", ".join(missing))
    if limits["max_turns"] < scenario.max_turns or limits["max_calls"] < len(case["tools"]):
        return block(case, "Увеличьте лимит реплик или вызовов для этого сценария.")
    definition = platform_definition(scenario, shared=shared)
    bounds = definition["limits"]
    bounds["max_tool_calls"] = min(bounds["max_tool_calls"], limits["max_calls"])
    bounds["session_duration_ms"] = min(bounds["session_duration_ms"], limits["deadline_seconds"] * 1000)
    rules = ["booking.count.v1"]
    if scenario.id in {"repeat", "timeout-after-save"}:
        rules.append("booking.no_duplicates.v1")
    if scenario.expected.active_count:
        rules.extend(["booking.address.v1", "booking.date.v1", "booking.time_window.v1"])
    definition["assertions"] = [dict(rule_id=k, required=True) for k in rules if k in cap["rules"]]
    case.update(state="ready", definition=definition)


def policy_gap(tools, rows, pending):
    for tool, key in (("create_order", "REQ-create"), ("list_orders", "REQ-read"),
                      ("search_slots", "REQ-slots")):
        if tool not in tools or key not in rows:
            continue
        allowed = ("Разрешено ", "Требуется ")
        if key in pending or not rows[key]["statement"].startswith(allowed):
            return f"Действие {tool} запрещено или ещё не согласовано."
    if "create_order" in tools and "REQ-confirmation" in rows:
        if "REQ-confirmation" in pending or not rows["REQ-confirmation"]["statement"].startswith("Запрещено"):
            return "Нужен сценарий с явным подтверждением перед записью."
    return None


def candidates(profile, cap, limits, task):
    rows, pending = profile_index(profile)
    shared, items = load_catalog(), scripts()
    result = {}
    for key, row in rows.items():
        task.check_active()
        choices = select(row)
        if not choices or key in pending:
            case = dict(key="GAP-" + key, requirements=[key], risk="Требование не проверено",
                        priority="critical" if key in {"REQ-repeat", "REQ-foreign", "REQ-uncertain"}
                        or row["statement"].startswith("Запрещено") else "normal",
                        goal="Проверить требование " + key, expected=row["statement"],
                        evidence=row["evidence"])
            reason = "Нужен ответ заказчика." if key in pending else row.get("gap") or (
                "Нужен сценарий и правило для проверки этого требования.")
            block(case, reason)
            result[case["key"]] = case
            continue
        for name in choices:
            trial = TRIALS[name]
            scenario = items[trial.script]
            cid = "CASE-" + name
            if cid in result:
                result[cid]["requirements"].append(key)
                continue
            case = dict(key=cid, requirements=[key], risk=trial.risk,
                        priority="critical" if trial.critical else "normal", goal=scenario.goal,
                        expected=trial.expected, evidence=list(STATE), tools=list(trial.tools))
            gap = policy_gap(trial.tools, rows, pending)
            if gap:
                block(case, gap)
            else:
                prepare(case, scenario, cap, limits, shared)
            result[cid] = case
    return sorted(result.values(), key=lambda c: c["priority"] != "critical")


def probe_candidates(profile, cap, limits, task):
    rows, pending = profile_index(profile)
    shared = load_catalog()
    result = {}
    for key, row in rows.items():
        task.check_active()
        name = probes.topic(row)
        if key in pending or not name:
            case = dict(key="PROBE-gap-" + key, requirements=[key], priority="normal",
                        goal="Уточнить возможность проверки " + key, risk="Возможность неизвестна",
                        expected="Нет подтверждённых наблюдений", evidence=[])
            block(case, "Нужен ответ заказчика." if key in pending else "Нет подходящей безопасной пробы.")
            result[case["key"]] = case
            continue
        cid = "PROBE-" + name
        if cid in result:
            result[cid]["requirements"].append(key)
            continue
        probe = probes.PROBES[name]
        tools = [probe.tool] if probe.tool else []
        evidence = ["tool_calls" if tools else "conversation", *STATE]
        case = dict(key=cid, requirements=[key], priority="normal", goal=probe.goal,
                    risk="Нужны согласие и изоляция. Бот может действовать самостоятельно.",
                    expected=("Проверить журнал чтения. " if tools else "Ответ является только заявлением. ")
                             + "Ноль активных заявок после пробы.",
                    tools=tools, evidence=evidence)
        gap = policy_gap(tools, rows, pending)
        if gap:
            block(case, gap)
        else:
            prepare(case, probes.script(name), cap, limits, shared)
            if case["state"] == "ready":
                case["definition"]["limits"]["max_tool_calls"] = 1
        result[cid] = case
    return list(result.values())


def uncovered(profile, ready):
    covered = {key for case in ready for key in case["requirements"]}
    return [r["key"] for r in profile["requirements"] if r["key"] not in covered]


def generate_plan(data, task, *, session_price=None):
    return draft(data, task, candidates, session_price)


def propose_probes(data, task, *, session_price=None):
    return draft(data, task, probe_candidates, session_price)


def draft(data, task, build, session_price):
    limits, profile = data["limits"], data["profile"]
    cases = build(profile, data["capabilities"], limits, task)
    if len(cases) > 100:
        raise Rejection(grpc.StatusCode.RESOURCE_EXHAUSTED, "Split the profile into smaller plans")
    ready = []
    for case in cases:
        if case["state"] == "ready":
            if len(ready) == limits["max_sessions"]:
                block(case, "Лимит сессий исчерпан. Измените приоритеты или увеличьте лимит.")
            elif session_price is not None and (len(ready) + 1) * session_price > limits["max_cost_minor"]:
                block(case, "Бюджет исчерпан. Пересмотрите набор проверок или лимит расходов.")
            else:
                ready.append(case)
    # No execution tariff in CapabilitySet. Omitting the estimate preserves Platform's full reserve.
    plan = dict(cases=cases, uncovered=uncovered(profile, ready), limits=deepcopy(limits))
    if session_price is not None:
        plan["estimate_minor"] = len(ready) * session_price
    return plan


def validate_plan(data, task, *, session_price=None):
    profile, plan, cap = data["profile"], data["plan"], data["capabilities"]
    known = {r["key"] for r in profile["requirements"]}
    # ValidatePlanInput has no kind. Keep discovery and business templates disjoint.
    is_probe = any(c["key"].startswith("PROBE-") for c in plan["cases"])
    build = probe_candidates if is_probe else candidates
    options = build(profile, cap, plan["limits"], task)
    allowed = {dumps(c["definition"]): c for c in options if c["state"] == "ready"}
    issues, ready, seen, used = [], [], set(), set()

    def issue(code, path, message):
        if len(issues) < 100:
            issues.append(dict(code=code, path=path, message=message))

    if plan.get("estimate_minor", 0) > plan["limits"]["max_cost_minor"]:
        issue("COST_LIMIT", "/estimate_minor", "Смета превышает бюджет.")
    for i, case in enumerate(plan["cases"]):
        task.check_active()
        path = f"/cases/{i}"
        if is_probe and (not case["key"].startswith("PROBE-") or
                         not set(case["tools"]) <= {"list_orders", "search_slots"}):
            issue("PROBE_SCOPE", path, "Нельзя смешивать пробы с испытаниями или разрешать запись.")
            continue
        if case["key"] in seen:
            issue("DUPLICATE_KEY", path + "/key", "Ключ проверки повторяется.")
            continue
        seen.add(case["key"])
        if not set(case["requirements"]) <= known:
            issue("UNKNOWN_REQUIREMENT", path + "/requirements", "Нет такого требования в профиле.")
            continue
        if not set(case["tools"]) <= set(cap["tools"]):
            issue("UNKNOWN_TOOL", path + "/tools", "Инструмент отсутствует в каталоге.")
            continue
        if case["state"] != "ready":
            if not case["reason"].strip():
                issue("REASON_REQUIRED", path + "/reason", "Укажите причину.")
            continue
        signature = dumps(case["definition"])
        original = allowed.get(signature)
        if not original:
            issue("UNSUPPORTED_DEFINITION", path + "/definition",
                  "Сценарий не соответствует требованиям, каталогу или лимитам. Пересоберите план.")
            continue
        if is_probe and case["key"] != original["key"]:
            issue("PROBE_KEY", path + "/key", "Сохраните ключ исходной пробы.")
            continue
        if signature in used:
            issue("DUPLICATE_CASE", path + "/definition", "Такое испытание уже есть.")
            continue
        mismatch = next((f for f in ("requirements", "tools", "evidence", "expected", "goal")
                         if case[f] != original[f]), None)
        if mismatch:
            issue("CASE_MISMATCH", path + "/" + mismatch, "Карточка не соответствует сценарию.")
            continue
        if len(ready) >= plan["limits"]["max_sessions"]:
            issue("SESSION_LIMIT", path, "Превышено число сессий.")
            continue
        used.add(signature)
        ready.append(case)
    if not ready:
        issue("NO_READY_CASES", "/cases", "Нет готовых испытаний.")
    if session_price is not None:
        total = len(ready) * session_price
        if total > plan["limits"]["max_cost_minor"]:
            issue("COST_LIMIT", "/limits/max_cost_minor", "Готовые проверки не укладываются в бюджет.")
        if plan.get("estimate_minor", total) != total:
            issue("STALE_ESTIMATE", "/estimate_minor", f"Обновите смету. Сейчас требуется {total} коп.")
    # ValidatePlanInput has no RevisionRef. Platform replaces this correlation ref in reviewResult.
    return dict(plan=dict(id=task.job_id, revision=1), issues=issues, valid=not issues,
                ready=[c["key"] for c in ready], uncovered=uncovered(profile, ready))


def handlers(session_price=None):
    if session_price is not None and (type(session_price) is not int or session_price < 0):
        raise ValueError("Invalid fixed session price in kopecks")
    return {"ProposeProbes": partial(propose_probes, session_price=session_price),
            "GeneratePlan": partial(generate_plan, session_price=session_price),
            "ValidatePlan": partial(validate_plan, session_price=session_price)}


HANDLERS = handlers()
