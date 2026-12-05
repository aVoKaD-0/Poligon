"""Read-only git export, pinned inputs; never checks out or edits other components."""
from pathlib import Path
import hashlib
import json
import subprocess

ROOT = Path(__file__).resolve().parents[1]
SOURCES = {
    "platform": "2bbe2ec03329b296c7d39db638314e9315b7bfb1",
    "runner": "e20706078cd512d544a27b5da7e4d459e471875b",
    "environment": "dd89ab16af83b719a28d393bfcd46d75f4fa12c2",
}
FILES = {
    "platform": ["platform/contracts/schemas/assessment.json", "platform/contracts/schemas/scenario.json",
        "platform/contracts/schemas/execution-manifest.json", "platform/contracts/schemas/artifact-ref.json",
        "platform/contracts/proto/poligon/control/v1/control.proto", "platform/contracts/proto/validation.proto",
        "platform/contracts/catalog/builtin.v1.json", "platform/internal/platform/validation.go",
        "platform/contracts/catalog/integration.v1.json", "platform/contracts/fixtures/scenario-integration.v1.json",
        "platform/internal/platform/integration_catalog.go", "platform/internal/platform/control.go",
        "platform/internal/platform/artifacts.go", "platform/internal/platform/events.go",
        "platform/internal/platform/runs.go", "platform/deploy/nats.conf"],
    "runner": ["runner/contracts/proto/poligon/control/v1/control.proto",
        "runner/contracts/fixtures/simulation.status.v1.ndjson", "runner/contracts/fixtures/execution-manifest.v1.json",
        "runner/internal/execution/journal.go", "runner/internal/execution/dialogue.go",
        "runner/internal/execution/engine.go", "runner/docs/integration.md"],
    "environment": ["environment/pkg/api/models.go", "environment/contracts/proto/poligon/environment/v1/environment.proto",
        "environment/contracts/proto/poligon/control/v1/control.proto", "environment/contracts/schemas/finalization.json",
        "environment/contracts/fixtures/validate-request.json", "environment/contracts/fixtures/validate-response.json",
        "environment/contracts/fixtures/finalize-request.json", "environment/contracts/fixtures/finalize-response.json",
        "environment/contracts/fixtures/snapshot.json", "environment/contracts/fixtures/audit.ndjson"],
}


def main():
    lock = []
    resources = []
    resource_names = {"platform/contracts/catalog/integration.v1.json": "platform-integration.v1.json",
                      "platform/contracts/fixtures/scenario-integration.v1.json": "scenario-integration.v1.json"}
    for owner, files in FILES.items():
        commit = subprocess.check_output(["git", "rev-parse", SOURCES[owner]], cwd=ROOT).decode().strip()
        for path in files:
            data = subprocess.check_output(["git", "show", f"{commit}:{path}"], cwd=ROOT)
            target = ROOT / "contracts" / "upstream" / path
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(data)
            lock.append(dict(commit=commit, path=path, sha256=hashlib.sha256(data).hexdigest()))
            if path in {"platform/contracts/schemas/execution-manifest.json", "platform/contracts/schemas/assessment.json",
                        "environment/contracts/schemas/finalization.json"}:
                dest = ROOT / "src/poligon_intelligence/worker_contracts" / Path(path).name
                dest.parent.mkdir(parents=True, exist_ok=True)
                dest.write_bytes(data)
            if path in resource_names:
                dest = ROOT / "src" / "poligon_intelligence" / "data" / resource_names[path]
                dest.parent.mkdir(parents=True, exist_ok=True)
                dest.write_bytes(data)
                resources.append(dict(path=path, resource=resource_names[path], sha256=hashlib.sha256(data).hexdigest()))
            if owner == "platform" and path.endswith("control.proto"):
                dest = ROOT / "contracts" / "proto" / "poligon" / "control" / "v1" / "control.proto"
                dest.parent.mkdir(parents=True, exist_ok=True)
                dest.write_bytes(data)
    (ROOT / "contracts" / "upstream.lock.json").write_text(json.dumps(lock, indent=2) + "\n", encoding="utf-8")
    source = dict(schema_version=1, repository="https://github.com/aVoKaD-0/Poligon", branch="platform",
                  commit=SOURCES["platform"], contracts=resources)
    (ROOT / "src/poligon_intelligence/data/platform-source.json").write_text(
        json.dumps(source, indent=2) + "\n", encoding="utf-8", newline="\n")


if __name__ == "__main__":
    main()
