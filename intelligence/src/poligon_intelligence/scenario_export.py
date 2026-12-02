"""Scenario definitions referencing published catalog IDs; no API registrations here."""
from uuid import NAMESPACE_URL, uuid5

from pydantic import TypeAdapter
from .models import ID, Scenario
from .platform_catalog import SharedCatalog, load_catalog


def platform_definition(scenario: Scenario, *, dataset_item_id: str | None = None,
                        shared: SharedCatalog | None = None) -> dict:
    scenario = Scenario.model_validate(scenario.model_dump())
    if scenario.initial.orders:
        raise ValueError("Initial orders require a separate Environment/Runner bootstrap contract")
    shared = shared or load_catalog()
    template = shared.template
    environment = shared.version("environment")
    if dataset_item_id is None:
        dataset_item_id = (template["dataset_item_id"] if scenario.id == "timeout-after-save" else
                           str(uuid5(NAMESPACE_URL, f"poligon-scenario-template:v1/{scenario.id}/{scenario.version}")))
    TypeAdapter(ID).validate_python(dataset_item_id)
    return dict(schema_version=1, dataset_item_id=dataset_item_id, title=scenario.goal, modality="text",
        environment_version_id=environment["id"], template_id=environment["definition"]["template_id"],
        template_version=environment["definition"]["template_version"],
        initial_fixture={"clients": list(scenario.initial.clients.values()), "slots": list(scenario.initial.slots.values())},
        actor_customer_ref=scenario.client_id, virtual_clock=template["virtual_clock"], business_timezone=template["business_timezone"],
        client_goal=scenario.goal, client_known_facts={"intelligence_scenario": scenario.model_dump()},
        simulator_version_id=shared.version("simulator")["id"], fault_rules=scenario.fault_rules,
        assertions=[{"rule_id": "booking.count.v1", "required": True}],
        limits={"max_client_turns": scenario.max_turns, "max_tool_calls": template["limits"]["max_tool_calls"],
                "session_duration_ms": template["limits"]["session_duration_ms"]},
        seed_policy=template["seed_policy"])
