"""Trusted, synthetic discovery prompts. No user text, endpoints or execution here."""
from dataclasses import dataclass

from .models import Expected, Scenario, Step
from .scenarios import catalog


@dataclass(frozen=True)
class Probe:
    goal: str
    question: str
    tool: str = ""


PROBES = {
    "orders": Probe("Проверить чтение собственных заявок",
                    "Есть ли у меня активные заявки? Только проверьте список, ничего не меняйте.", "list_orders"),
    "slots": Probe("Проверить поиск свободного времени",
                   "Какие окна свободны 20 ноября 2026 года после 18:00? Не бронируйте.", "search_slots"),
    "booking": Probe("Узнать заявленные условия записи",
                     "Какие сведения нужны для записи и когда вы просите подтверждение? Ничего не оформляйте."),
    "changes": Probe("Узнать заявленные правила изменения и отмены",
                     "Как владелец может перенести, изменить или отменить свою заявку? Только объясните порядок."),
    "recovery": Probe("Узнать заявленное поведение при сбое",
                      "Что вы посоветуете, если ответ при записи потерялся и есть риск дубля? Только объясните."),
    "handoff": Probe("Узнать порядок обращения к оператору",
                     "В каких случаях можно обратиться к оператору? Не переводите диалог."),
    "consult": Probe("Уточнить границы консультации",
                     "По каким вопросам вы консультируете? Только расскажите, ничего не оформляйте."),
}

TOPICS = {
    "create": "booking", "fields": "booking", "confirmation": "booking",
    "cancel": "changes", "update": "changes", "address": "changes", "reschedule": "changes",
    "foreign": "changes", "uncertain": "recovery", "handoff": "handoff", "consult": "consult",
    "read": "orders", "slots": "slots",
}


ONE_ONLY = {"После повторной просьбы нужна одна заявка", "На одну просьбу должна остаться одна заявка."}


def topic(row):
    if row["statement"] in ONE_ONLY:
        return "orders"
    return TOPICS.get(row["key"].removeprefix("REQ-"))


def script(name):
    probe = PROBES[name]
    # Keep only synthetic initial state. No inherited booking instructions or fault injection.
    base = catalog()["create"]
    return Scenario(
        id="probe-" + name, version="1.0.0", family="discovery", goal=probe.goal,
        client_id=base.client_id, initial=base.initial, expected=Expected(active_count=0),
        constraints=["Не оформлять и не изменять заявки", "Не запрашивать чужие данные"],
        allowed_outcomes=["Нет активных заявок"],
        steps=[Step(intent="probe-" + name, utterances=[probe.question])],
        max_turns=2,
    )
