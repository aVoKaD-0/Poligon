"""Deterministic wire fixtures using the published catalog; no target DB registration."""
import base64
import json
from pathlib import Path
import sys
from uuid import NAMESPACE_URL, uuid5

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "src"))
from poligon_intelligence.capabilities import definition, definition_hash, publication, schema_hashes
from poligon_intelligence.models import dumps
from poligon_intelligence.platform_catalog import load_catalog
from poligon_intelligence.scenario_export import platform_definition
from poligon_intelligence.scenarios import catalog
from poligon_intelligence.simulator import next_turn


def uid(name):
    return str(uuid5(NAMESPACE_URL, "poligon-provider-integration-fixture:v1/" + name))


def main():
    folder = ROOT / "contracts" / "fixtures" / "integration"
    folder.mkdir(parents=True, exist_ok=True)
    def write(name, value):
        (folder / name).write_text(json.dumps(value, ensure_ascii=False, indent=2) + "\n", encoding="utf-8", newline="\n")
    (ROOT / "contracts" / "capabilities.v1.json").write_text(
        json.dumps(publication(), ensure_ascii=False, indent=2) + "\n", encoding="utf-8", newline="\n")
    scenario = catalog()["timeout-after-save"]
    shared = load_catalog()
    ids = {kind: shared.version(kind)["id"] for kind in ("simulator", "evaluator")}
    write("fixture-info.json", {"schema_version": 1, "test_only": True, "catalog_registered": False,
        "version_ids": ids, "simulation_id_in_examples": uid("simulation-example"),
        "platform_source": shared.source,
        "instructions": "Version IDs come from the published Platform registration fixture. This wire probe does not register them in a target DB. Use actual Open simulation_id and bind dataset_item_id to the scenario resource before publication."})
    value = platform_definition(scenario, shared=shared)
    write("validate-request.json", value)
    write("validate-response.json", {"errors": [], "warnings": []})
    write("validate-error-response.json", {"errors": [{"path": "/template_id", "code": "UNSUPPORTED", "message": "Expected published Environment field-service"}], "warnings": []})
    for kind in ("simulator", "evaluator"):
        write(f"capabilities-{kind}-request.json", {"version_id": ids[kind], "kind": kind, "modality": "text", "scenario": value})
        write(f"capabilities-{kind}-response.json", {"supported": True, "errors": [], "schema_hashes": schema_hashes(),
            "capability_version": definition(kind)["capability_version"], "definition": definition(kind), "definition_sha256": definition_hash(kind)})
    scope = dict(project_id=uid("project"), run_id=uid("run"), session_id=uid("session"), attempt_no=1)
    write("open-request.json", {"context": scope, "request_id": uid("open"),
        "scenario_json": base64.b64encode(dumps(scenario.model_dump()).encode()).decode(), "seed": "42", "mode": "scripted"})
    write("open-response.json", {"simulation_id": uid("simulation-example"), "capability_version": "text.v1",
        "seed_support": "scripted_exact_model_best_effort"})
    write("next-request.json", {"context": scope, "request_id": uid("next"), "simulation_id": uid("simulation-example"), "step": 0})
    action, metadata = next_turn(scenario, [], 0, seed=42)
    write("next-response.json", {"simulation_id": uid("simulation-example"), "step": 0,
        **action.model_dump(), "metadata_json": base64.b64encode(dumps(metadata).encode()).decode()})
    finish, metadata = next_turn(scenario, [], len(scenario.steps), seed=42)
    write("finish-response.json", {"simulation_id": uid("simulation-example"), "step": len(scenario.steps),
        **finish.model_dump(), "metadata_json": base64.b64encode(dumps(metadata).encode()).decode()})
    write("close-request.json", {"context": scope, "request_id": uid("close"), "simulation_id": uid("simulation-example")})
    write("close-response.json", {"closed": True})
    write("auth-errors.json", {"missing_or_unknown_or_duplicate_credential": "UNAUTHENTICATED",
        "platform_calls_simulation": "PERMISSION_DENIED", "runner_calls_validation": "PERMISSION_DENIED",
        "platform_or_runner_calls_EvaluateSession": "PERMISSION_DENIED"})
    from grpc_tools import protoc
    import grpc_tools
    source = ROOT / "contracts" / "proto"
    result = protoc.main(["grpc_tools.protoc", f"-I{source}", f"-I{Path(grpc_tools.__file__).parent / '_proto'}",
        "--include_imports", f"--descriptor_set_out={folder / 'intelligence.v1.protoset'}",
        str(source / "poligon/intelligence/v1/intelligence.proto")])
    if result:
        raise SystemExit(result)
    print("Generated integration fixtures with published catalog IDs; no target DB registration")


if __name__ == "__main__": main()
