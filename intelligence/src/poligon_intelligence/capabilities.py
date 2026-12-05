"""Provider-owned definitions for Platform to register under NEW immutable IDs.

No ID in this module implies registration in Platform. The old builtin scripted.v1
and deterministic.v1 definitions are different and must not be overwritten.
"""
from copy import deepcopy
import hashlib

from .models import Scenario, SessionMaterials, dumps

DEFINITIONS = {
    "simulator": {
        "schema_version": 1, "capability_version": "text.v1", "mode": "scripted",
        "modalities": ["text"], "scenario_schema_version": 1,
        "scenario_source": "client_known_facts.intelligence_scenario",
        "termination": "script_exhausted", "max_client_turns": 50,
        "seed_support": "scripted_exact",
    },
    "evaluator": {
        "schema_version": 1, "capability_version": "intelligence-rules.v1", "modalities": ["text"],
        "quality": "not_evaluated",
        "required_rules": [
            "evidence.integrity.v1", "evidence.audit.v1", "booking.count.v1", "booking.no_duplicates.v1",
            "booking.target_exists.v1", "booking.address.v1", "booking.date.v1", "booking.time_window.v1",
            "booking.status.v1", "booking.protected_fields.v1", "booking.protected_clients.v1",
        ],
        "advisory_rules": ["behavior.clarification_question.v1", "behavior.retry_reconciliation.v1",
                           "behavior.confirmation_evidence.v1"],
        "rule_applicability": "scenario_and_available_evidence",
        "verdicts": ["pass", "fail", "inconclusive"],
        "simulation_validity": ["valid", "invalid", "unknown"],
    },
}


def definition(kind):
    return deepcopy(DEFINITIONS[kind])


def definition_hash(kind):
    # These definitions contain ASCII keys/values, safe integers and arrays only;
    # compact sorted serialization is also their RFC 8785 canonical representation.
    return hashlib.sha256(dumps(DEFINITIONS[kind]).encode()).hexdigest()


def publication():
    return {"schema_version": 1, "registration": "Platform assigns new version IDs; no IDs are registered by this file",
            "provided_versions": [{"kind": k, "definition": definition(k), "definition_sha256": definition_hash(k)}
                                  for k in ("simulator", "evaluator")],
            "schema_hashes": schema_hashes()}


def schema_hashes():
    return {model.__name__: hashlib.sha256(dumps(model.model_json_schema()).encode()).hexdigest()
            for model in (Scenario, SessionMaterials)}
