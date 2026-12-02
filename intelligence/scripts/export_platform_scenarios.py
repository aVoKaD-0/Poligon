"""Export definitions using the exact published Platform integration catalog."""
import argparse
import hashlib
from pathlib import Path
import sys

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "src"))
from poligon_intelligence.models import dumps, loads
from poligon_intelligence.platform_catalog import load_catalog
from poligon_intelligence.scenario_export import platform_definition
from poligon_intelligence.scenarios import catalog


def main():
    import jsonschema
    parser = argparse.ArgumentParser()
    parser.add_argument("--output", default="output/platform-scenarios")
    parser.add_argument("--scenario", action="append", choices=list(catalog()), help="Default: timeout-after-save; repeat for several templates")
    parser.add_argument("--dataset-item-id", help="ID of the actual scenario resource returned by Platform; single-scenario export only")
    parser.add_argument("--catalog", help="Optional path to the exact pinned published catalog bytes")
    args = parser.parse_args()
    selected = args.scenario or ["timeout-after-save"]
    if args.dataset_item_id and len(selected) != 1:
        parser.error("--dataset-item-id requires exactly one scenario")
    shared = load_catalog(args.catalog)
    output = Path(args.output)
    schema = loads((ROOT / "contracts/upstream/platform/contracts/schemas/scenario.json").read_text(encoding="utf-8"))
    prepared = []
    for sid in selected:
        result = platform_definition(catalog()[sid], dataset_item_id=args.dataset_item_id, shared=shared)
        jsonschema.validate(result, schema, format_checker=jsonschema.FormatChecker())
        prepared.append((sid, result))
    # Validate all inputs before creating any output files.
    output.mkdir(parents=True, exist_ok=True)
    exported = []
    for sid, value in prepared:
        raw = dumps(value)
        (output / f"{sid}.json").write_text(raw, encoding="utf-8", newline="\n")
        exported.append({"scenario_id": sid, "path": f"{sid}.json", "sha256": hashlib.sha256(raw.encode()).hexdigest(),
                         "dataset_item_binding": "caller_supplied_platform_resource" if args.dataset_item_id else "template_requires_platform_resource_id"})
    manifest = {"schema_version": 1, "platform_source": shared.source,
        "version_ids": {kind: shared.version(kind)["id"] for kind in ("environment", "simulator", "evaluator")},
        "registration_command": shared.registration_command, "catalog_registration_checked": False,
        "scenario_versions_published": False, "exports": exported,
        "next_step": "Seed the published catalog in the target Platform database; bind dataset_item_id to the actual scenario resource before publication"}
    (output / "export-manifest.json").write_text(dumps(manifest), encoding="utf-8", newline="\n")
    print(dumps(manifest))


if __name__ == "__main__": main()
