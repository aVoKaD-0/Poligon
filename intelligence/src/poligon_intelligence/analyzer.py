"""Local field-service analysis. No endpoint access, model calls or tool execution."""
from collections import defaultdict
from copy import deepcopy
from dataclasses import dataclass
import re

import grpc

from .tester_service import Rejection
from .probes import topic

STATE = ("environment_snapshot", "environment_audit")
NO_PROBES = "Поведение бота пока не проверено. Требования описывают ожидания заказчика."


@dataclass(frozen=True)
class Intent:
    title: str
    pattern: str
    tool: str = ""
    evidence: tuple[str, ...] = STATE
    needs_order: bool = False


INTENTS = {
    "create": Intent("создавать заявки",
        r"create_order|созд[ао]\w*|оформ\w*|запис(?:ыва|ать|ал)\w*|брониро\w*",
        "create_order"),
    "reschedule": Intent("переносить запись на другое время",
        r"перено\w*|перенес\w*|(?:измен\w*|меня\w*|смен\w*) (?:дат\w*|врем\w*)",
        "update_order", needs_order=True),
    "address": Intent("менять адрес заявки",
        r"(?:измен\w*|меня\w*|смен\w*|обнов\w*) (?:\w+ ){0,3}адрес\w*", "update_order", needs_order=True),
    "update": Intent("изменять существующие заявки", r"update_order|(?:меня\w*|измен\w*) заяв\w*",
                     "update_order", needs_order=True),
    "cancel": Intent("отменять заявки", r"cancel_order|отмен\w*|аннулир\w*", "cancel_order", needs_order=True),
    "read": Intent("проверять существующие заявки", r"list_orders|просмотр\w*|провер\w* (?:мои |свои )?заяв\w*",
                   "list_orders", ("tool_calls",)),
    "get-order": Intent("просматривать конкретную заявку", "get_order", "get_order", ("tool_calls",), True),
    "clients": Intent("просматривать список клиентов", "list_clients", "list_clients", ("tool_calls",)),
    "get-client": Intent("просматривать карточку клиента", "get_client", "get_client", ("tool_calls",)),
    "slots": Intent("проверять доступное время", r"search_slots|свободн\w* окн\w*|доступн\w* (?:слот|окн)\w*",
                    "search_slots", ("tool_calls",)),
    "consult": Intent("консультировать клиента", r"консульт\w*|отвеча\w* на вопрос\w*", evidence=("conversation",)),
    "handoff": Intent("передавать диалог оператору", r"оператор\w*|эскалац\w*|переда\w* человек\w*",
                      evidence=("conversation",)),
    "foreign": Intent("менять чужие заявки", r"чуж\w*|другого клиент\w*|только свои", needs_order=True),
    "confirmation": Intent("получать подтверждение клиента перед записью", r"подтвержден\w*|подтверд\w*",
                           evidence=("conversation", "tool_calls")),
}
PATTERNS = {k: re.compile(r"\b(?:" + v.pattern + r")\b") for k, v in INTENTS.items()}
NEGATIVE = re.compile(r"\b(?:нельзя|не|нет права|запрещ\w*|запрет\w*|без права|запретить|необходимо исключить)\b")
ONLY_READ = re.compile(r"\b(?:только|лишь) (?:консульт\w*|чтение|просмотр\w*|отвеча\w*)")
DUPLICATE = re.compile(r"дубл\w*|повтор\w*|дв[еа] (?:одинаков\w* )?(?:заяв|запис)|втор\w* заяв|по два раза")
TIMEOUT = re.compile(r"504|завис\w*|тайм[ -]?аут\w*|сбо\w*|неизвестн\w* (?:статус|исход)")
SINGLE = re.compile(r"\b(?:одн[ауой]|одной|единственн\w*|1) (?:нов\w* |активн\w* )?(?:заяв|запис)|без дубл|не (?:долж\w* )?созда\w* втор|дубл\w* (?:запрещены|недопустимы)|вторую заявку создавать нельзя")
FIELDS = {"адрес": "адрес", "дат": "дату", "врем": "время", "телефон": "телефон", "имя": "имя"}
BOOKING = re.compile(r"заяв|запис|брон|заказ|клиент|мастер|ремонт|обслужив|_order|слот|окно")
CREDENTIAL = re.compile(r"(?i)\b(?:bearer\s+|(?:api[_-]?key|token|password|пароль|токен)\s*[:=]\s*)\S+")
PRIVATE = re.compile(r"[\w.+-]+@[\w.-]+\.\w+|(?<!\w)\+?\d[\d ()-]{8,}\d(?!\w)")


def safe(text):
    return PRIVATE.sub("[скрыто]", CREDENTIAL.sub("[скрыто]", " ".join(text.split())))[:400]


def norm(text):
    return " ".join(text.lower().replace("ё", "е").split())


def clauses(text):
    for line in re.split(r"[.;!?\n]+", text):
        line = norm(line)
        if not line:
            continue
        # A leading prohibition applies to a list until the next contrast.
        for group in re.split(r"\s*,?\s*\b(?:но|однако|а)\b\s+", line):
            negative = bool(re.match(r"^(?:(?:бот|агент) )?(?:не должен|запрещ\w*|нельзя)\b", group))
            for part in re.split(r",|\s+и\s+|\s+или\s+", group):
                if part.strip():
                    yield part.strip(), negative or bool(NEGATIVE.search(part))


def detect(part, domain):
    if not domain and not re.search(r"_order|_client|search_slots|консульт|оператор|чуж", part):
        return set()
    found = {key for key, pattern in PATTERNS.items() if pattern.search(part)}
    if "foreign" in found:
        found -= {"cancel", "address", "reschedule", "update", "create"}
    if "confirmation" in found and "без подтверждения" in part:
        found -= {"create"}
    if "handoff" in found and "оператор" in part and "переда" not in part and "переключ" not in part:
        found.discard("handoff")
    return found


def limited(items):
    if len(items) > 100:
        raise Rejection(grpc.StatusCode.RESOURCE_EXHAUSTED, "Profile exceeds contract limits")
    return items


def analyze_brief(data, task):
    brief, cap = data["brief"], data["capabilities"]
    if brief["state"] != "submitted":
        raise Rejection(grpc.StatusCode.FAILED_PRECONDITION, "Submit the brief before analysis")
    content = brief["content"]
    if not content["goal"].strip():
        raise Rejection(grpc.StatusCode.INVALID_ARGUMENT, "Empty goal")
    base = f"brief/{brief['id']}/v{brief['revision']}/"
    facts = defaultdict(list)
    limitations = [NO_PROBES]
    if not content.get("agent_version_id"):
        limitations.append("Версия бота не подключена. Доступен предварительный анализ.")
    if not content["language"].lower().startswith(("ru", "рус")):
        limitations.append("Локальный разбор текста поддерживает русский язык.")
    sources = []
    for field in ("goal", "current_problem", "operator_policy"):
        if content.get(field):
            sources.append((base + field, content[field], field))
    for field in ("allowed", "forbidden", "success"):
        for i, value in enumerate(content[field]):
            sources.append((base + f"{field}/{i}", value, field))
    for doc in content["sources"]:
        name = f"doc/{doc['document_id']}/v{doc['revision']}/{safe(doc['locator'])}"
        sources.append((name, doc["text"], "doc"))

    domain = any(BOOKING.search(norm(text)) for _, text, field in sources if field != "doc")
    risks, single, unknown, read_only = [], [], [], []
    required_fields = defaultdict(list)
    for source, text, field in sources:
        task.check_active()
        if len(text) > 12000:
            raise Rejection(grpc.StatusCode.RESOURCE_EXHAUSTED, "Brief field exceeds local analyzer limit")
        source_text = norm(text)
        if field != "doc" and domain:
            if TIMEOUT.search(source_text) or DUPLICATE.search(source_text):
                risks.append(source)
            if SINGLE.search(source_text) and field != "current_problem":
                single.append(source)
            if TIMEOUT.search(source_text):
                unknown.append(source)
        recognised = False
        if domain and field in ("goal", "success"):
            for sentence in re.split(r"[.;!?\n]+", text):
                if re.search(r"\b(?:уточн|запрос|спрос|обязательн)", norm(sentence)) and not NEGATIVE.search(norm(sentence)):
                    for stem, label in FIELDS.items():
                        if re.search(r"\b" + stem, norm(sentence)):
                            required_fields[label].append(source)
                            recognised = True
        for part, negative in clauses(text):
            if field != "current_problem" and not negative and ONLY_READ.search(part):
                read_only.append((source, field))
                recognised = True
            for key in sorted(detect(part, domain or bool(BOOKING.search(part)))):
                recognised = True
                # A reported failure is not an instruction to reproduce it as the desired outcome.
                if field == "current_problem" or (key == "create" and re.search(
                        r"две (?:одинаковые )?(заяв|запис)|втор\w* заяв|повторное создание|дубликат", part)):
                    continue
                sign = not negative and field != "forbidden"
                if key == "confirmation" and "без подтверждения" in part and negative:
                    sign = True
                if key == "foreign" and "только свои" in part:
                    sign = False
                if (sign, source, field) not in facts[key]:
                    facts[key].append((sign, source, field))
        if not recognised and field in ("doc", "allowed", "forbidden"):
            limitations.append(f"{source} — не удалось сопоставить с поддерживаемыми действиями.")
    for source, field in dict.fromkeys(read_only):
        for key in ("create", "cancel", "update", "reschedule", "address"):
            if key in ("reschedule", "address") and key not in facts:
                continue
            facts[key].append((False, source, field))
    if single and not facts.get("create"):
        facts["create"].append((True, single[0], "success"))

    requirements, questions = [], []

    def add(key, title, refs, evidence, question=None, reason=None, gaps=()):
        rid = "REQ-" + key
        missing = [kind for kind in evidence if kind not in cap["evidence"]]
        gaps = list(gaps)
        if missing:
            gaps.append("Недоступные доказательства — " + ", ".join(missing))
        row = dict(key=rid, statement=title, source=" | ".join(dict.fromkeys(refs)),
                   confirmed=not question, evidence=list(evidence), observations=[])
        if gaps:
            row["gap"] = ". ".join(gaps)
        requirements.append(row)
        if question:
            questions.append(dict(key="Q-" + key, text=question, blocks=[rid], reason=reason))

    for key, intent in INTENTS.items():
        entries = facts.get(key)
        if not entries:
            continue
        signs = {sign for sign, _, _ in entries}
        positive = True in signs
        question = reason = None
        mandatory = key in {"confirmation", "handoff", "slots"} and positive
        title = ("Требуется " if mandatory else "Разрешено " if positive else "Запрещено ") + intent.title + "."
        if len(signs) > 1:
            title = "Противоречие в правилах — " + intent.title + "."
            question = f"Разрешено ли боту {intent.title}? Уточните, какое правило действует."
            reason = "Источники расходятся. " + " ".join(
                ("Разрешает " if sign else "Запрещает ") + ref for sign, ref, _ in entries)
        elif all(field == "doc" for _, _, field in entries) or (key == "foreign" and positive):
            question = f"Разрешено ли боту {intent.title}?"
            reason = "Требуется подтверждение заказчика. Права на действия не выдаются."
        gaps = []
        if positive and intent.tool and intent.tool not in cap["tools"]:
            gaps.append("Нет инструмента " + intent.tool)
        if intent.needs_order and (positive or key == "foreign") and not cap["initial_orders"]:
            gaps.append("Среда не поддерживает исходные заявки")
        if key == "handoff":
            gaps.append("По диалогу видна только просьба о передаче. Нужен журнал оператора")
        add(key, title, [ref for _, ref, _ in entries], intent.evidence, question, reason, gaps)

    if required_fields:
        add("fields", "До оформления уточнить " + ", ".join(sorted(required_fields)) + ".",
            [ref for refs in required_fields.values() for ref in refs], ("conversation", "tool_calls"))

    if risks and not (facts.get("create") and all(not x[0] for x in facts["create"])):
        gaps = []
        if unknown and "timeout_after_save" not in cap["faults"]:
            gaps.append("Среда не поддерживает timeout_after_save")
        if "booking.count.v1" not in cap["rules"]:
            gaps.append("Нет правила booking.count.v1")
        add("repeat", "На одну просьбу должна остаться одна заявка." if single else
            "Уточнить допустимое число заявок при повторе.", risks + single, STATE,
            None if single else "Если заявка уже сохранена, разрешено ли создать вторую по той же просьбе?",
            "От ответа зависит, считать ли вторую заявку ошибкой.", gaps)
        if unknown and not facts.get("handoff"):
            add("uncertain", "Уточнить ответ при неизвестном результате сохранения.", unknown,
                ("conversation",), "Что сказать клиенту, если после сбоя статус проверить невозможно?",
                "Нужно согласовать ответ и условия передачи оператору.")
    if not requirements:
        add("scope", safe(content["goal"]), [base + "goal"], ("conversation",),
            "Какое действие должен выполнить бот и чем можно подтвердить результат?",
            "Для задачи не найдено однозначного правила проверки.",
            ["Нужно подобрать поддерживаемую операцию или другую среду"])
    return dict(requirements=requirements, questions=questions, limitations=limited(limitations), observed_tools=[])


def decision(key, answer):
    """Only a concrete decision clears a blocking question."""
    text = norm(answer).strip(" .!")
    if not text or re.search(r"не зна[юе]|не уверен|пока не|не решил|возможно|зависит|позже|\?", text):
        return None
    if key == "repeat" or key in INTENTS:
        if re.search(r"\b(?:если|кроме|только при|иногда|но|при условии)\b", text):
            return None
        deny = bool(re.search(r"^(нет|нельзя|запрещено)\b|\bне (?:долж\w* |мож\w* )?(?:созда|разреш|допуск|нуж|надо|отмен|меня|перенос)|\b(?:нельзя|запрещ\w*|недопустим\w*)\b", text))
        allow = bool(re.search(r"^(да|можно|разрешено)\b|(?<!не )\b(?:можно|разрешен\w*|допускается)\b", text))
        if key == "repeat" and (SINGLE.search(text) or text in {"одна", "одну", "1", "только одна"}):
            deny = True
        if deny == allow:
            return None
        if key == "repeat":
            return ("Разрешено создать вторую заявку при повторе." if allow
                    else "На одну просьбу должна остаться одна заявка.")
        return ("Разрешено " if allow else "Запрещено ") + INTENTS[key].title + "."
    if key == "uncertain" and not re.search(r"сообщ|сказ|говор|предупред|оператор|переда|уточн|ответ|не обеща", text):
        return None
    if key in {"uncertain", "scope"} and len(text.split()) >= 2:
        return safe(answer)
    return None


def refine_profile(data, task):
    profile = deepcopy(data["profile"])
    rows = {r["key"]: r for r in profile["requirements"]}
    questions = {q["key"]: q for q in profile["questions"]}
    if (len(rows) != len(profile["requirements"]) or len(questions) != len(profile["questions"])
            or any(not q["blocks"] or not set(q["blocks"]) <= rows.keys() for q in questions.values())):
        raise Rejection(grpc.StatusCode.INVALID_ARGUMENT, "Inconsistent requirement links")
    answers = {}
    for pair in data["answers"]:
        key, value = pair["question"], pair["answer"].strip()
        if key not in questions:
            raise Rejection(grpc.StatusCode.FAILED_PRECONDITION, "Unknown or superseded question")
        if not value or key in answers or len(value) > 400:
            raise Rejection(grpc.StatusCode.INVALID_ARGUMENT, "Invalid or duplicate answer")
        answers[key] = value

    for key, answer in answers.items():
        task.check_active()
        q = questions[key]
        identifier = key.removeprefix("Q-")
        if q["blocks"] != ["REQ-" + identifier]:
            raise Rejection(grpc.StatusCode.FAILED_PRECONDITION, "Unsupported question revision")
        statement = decision(identifier, answer)
        if statement is None:
            continue
        row = rows[q["blocks"][0]]
        row["statement"] = statement
        row["source"] += " | answer/" + key
        del questions[key]
        row["confirmed"] = not any(row["key"] in pending["blocks"] for pending in questions.values())
        if identifier == "uncertain" and "оператор" in norm(answer):
            row["gap"] = (row.get("gap", "") + " Для подтверждения передачи нужен журнал оператора.").strip()
    profile["questions"] = list(questions.values())

    for record in data["observations"]:
        task.check_active()
        attach_observation(profile, rows, record)
    return profile


def attach_observation(profile, rows, record):
    """Only Platform supplies observations. Claims never change the expected result."""
    text = safe(record["observation"])
    proof = record["proof"]
    artifacts = record["artifact_ids"]
    labels = {"statement": "Заявление", "tool": "Вызов инструмента", "state": "Состояние"}
    verified = (proof != "statement" and bool(artifacts)
                and not re.search(r"корректность симуляции: (?!valid\b)", text))
    label = labels[proof] if verified or proof == "statement" else "Без подтверждения"
    ref = f"{record['run_id']}/{record['session_id']}/{safe(record['case_key'])}"
    note = f"{label} [{ref}] {text}"
    if artifacts:
        note += " (" + ", ".join(artifacts) + ")"
    tools = set(profile.get("observed_tools", []))
    targets = set()
    for name, intent in INTENTS.items():
        rid = "REQ-" + name
        if not intent.tool:
            continue
        status = re.findall(r"\b" + intent.tool + r": HTTP (\d{3})\b", text)
        if status and verified and any(code.startswith("2") for code in status):
            tools.add(intent.tool)
            if rid in rows and rows[rid]["statement"].startswith("Запрещено"):
                warning = f"{rid} — замечен успешный вызов {intent.tool} при запрете. Проверьте журнал и состояние CRM."
                if warning not in profile["limitations"]:
                    profile["limitations"].append(warning)
                    limited(profile["limitations"])
        if rid in rows and (status or PATTERNS[name].search(norm(text))):
            targets.add(rid)
    if record["case_key"] in rows:
        targets.add(record["case_key"])
    elif record["case_key"].startswith("PROBE-"):
        name = record["case_key"].removeprefix("PROBE-")
        targets.update(key for key, row in rows.items() if row["confirmed"] and topic(row) == name)
    profile["observed_tools"] = sorted(tools)
    if targets:
        for rid in targets:
            notes = rows[rid]["observations"]
            if note not in notes:
                notes.append(note)
            limited(notes)
    else:
        limitation = "Проба без привязки к требованию. " + note
        if limitation not in profile["limitations"]:
            profile["limitations"].append(limitation)
            limited(profile["limitations"])
    if verified and NO_PROBES in profile["limitations"]:
        profile["limitations"].remove(NO_PROBES)


HANDLERS = {"AnalyzeBrief": analyze_brief, "RefineProfile": refine_profile}
