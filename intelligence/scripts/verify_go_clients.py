"""Real published Go consumer -> actual Python integration-profile process.

Exports pinned providers into ignored output and starts actual Environment/Intelligence.
Uses Platform's existing validator, catalog and canonical code unchanged. No database,
storage, NATS or target-catalog registration is claimed by this probe.
"""
from contextlib import closing
import hashlib
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import sys
import time

import grpc
from poligon_intelligence.platform_catalog import load_catalog
from poligon_intelligence.scenarios import catalog
from poligon_intelligence.scenario_export import platform_definition

ROOT = Path(__file__).resolve().parents[1]


def export_component(commit, component, destination):
    """Export exact blobs. git archive can apply Windows working-tree conversion,
    changing go:embed schema bytes and producing a false provider hash mismatch.
    No registered runtime artifacts are read or normalized here.
    """
    tree = subprocess.check_output(["git", "ls-tree", "-r", "-z", "--full-tree", commit, "--", component], cwd=ROOT.parent)
    entries = []
    for item in tree.split(b"\x00"):
        if not item:
            continue
        metadata, name = item.split(b"\t", 1)
        mode, kind, oid = metadata.split()
        target = (destination / name.decode("utf-8")).resolve()
        if mode not in {b"100644", b"100755"} or kind != b"blob" or not target.is_relative_to(destination.resolve()):
            raise ValueError("unsupported or unsafe provider source entry")
        entries.append((oid, target, mode))
    if not entries:
        raise ValueError("provider source component is missing")
    raw = subprocess.check_output(["git", "cat-file", "--batch"], cwd=ROOT.parent,
                                  input=b"".join(oid + b"\n" for oid, _, _ in entries))
    offset = 0
    for expected, target, mode in entries:
        end = raw.index(b"\n", offset)
        oid, kind, size = raw[offset:end].split()
        start, length = end + 1, int(size)
        if oid != expected or kind != b"blob" or raw[start + length:start + length + 1] != b"\n":
            raise ValueError("invalid Git blob export")
        target.parent.mkdir(parents=True, exist_ok=True)
        target.write_bytes(raw[start:start + length])
        if os.name != "nt" and mode == b"100755":
            target.chmod(target.stat().st_mode | 0o111)
        offset = start + length + 1


def main():
    shared = load_catalog()
    platform_commit = "e925ff0bffd38e923fa540f6e8f5222b775cc4fb"
    lock = json.loads((ROOT / "contracts/upstream.lock.json").read_text())
    environment_commit = next(row["commit"] for row in lock if row["path"].startswith("environment/"))
    output = ROOT / "output/go-clients"
    source = output / platform_commit
    source.mkdir(parents=True, exist_ok=True)
    for commit, component in ((platform_commit, "platform"), (environment_commit, "environment")):
        export_component(commit, component, source)
    platform = source / "platform"
    fixture = ROOT / "tests/go/platform_provider_probe_test.go.txt"
    (platform / "internal/platform/intelligence_provider_probe_test.go").write_bytes(fixture.read_bytes())
    def endpoint():
        with closing(socket.socket()) as s:
            s.bind(("127.0.0.1", 0))
            return f"127.0.0.1:{s.getsockname()[1]}"
    intelligence_endpoint, environment_endpoint = endpoint(), endpoint()
    export = output / ("exported-" + secrets.token_hex(6))
    eligible, blocked = [], []
    for sid, scenario in catalog().items():
        if scenario.initial.orders:
            try:
                platform_definition(scenario)
            except ValueError as exc:
                if "Initial orders" not in str(exc):
                    raise
                blocked.append(sid)
                continue
            raise RuntimeError("Recheck initial order support with Environment")
        eligible.append(sid)
    print("Blocked by initial orders:", blocked, flush=True)
    subprocess.run([sys.executable, str(ROOT / "scripts/export_platform_scenarios.py"), "--output", str(export),
                    *[arg for sid in eligible for arg in ("--scenario", sid)]],
                   cwd=ROOT, check=True, stdout=subprocess.PIPE)
    env = dict(os.environ, INTELLIGENCE_PROFILE="integration", INTELLIGENCE_TOKEN="",
        INTELLIGENCE_BIND=intelligence_endpoint, INTELLIGENCE_DB=str(output / f"probe-{secrets.token_hex(8)}.sqlite3"),
        PLATFORM_SERVICE_TOKEN=secrets.token_urlsafe(32), RUNNER_SERVICE_TOKEN=secrets.token_urlsafe(32),
        INTELLIGENCE_SIMULATOR_VERSION_ID="", INTELLIGENCE_EVALUATOR_VERSION_ID="", INTELLIGENCE_CATALOG_PATH="",
        INTELLIGENCE_PROBE_ENDPOINT=intelligence_endpoint, INTELLIGENCE_PROBE_FIXTURES=str(ROOT / "contracts/fixtures/integration"),
        INTELLIGENCE_PROBE_EXPORT=str(export / "timeout-after-save.json"), INTELLIGENCE_PROBE_ENVIRONMENT_ENDPOINT=environment_endpoint,
        INTELLIGENCE_PROBE_DEFINITIONS=str(ROOT / "contracts/capabilities.v1.json"),
        ENVIRONMENT_MODE="integration", ENVIRONMENT_GRPC_ADDR=environment_endpoint, ENVIRONMENT_HTTP_ADDR="127.0.0.1:0",
        ENVIRONMENT_CONTROL_ADDR="127.0.0.1:1", ENVIRONMENT_CONTROL_TOKEN=secrets.token_urlsafe(32), GOTOOLCHAIN="local")
    flags = subprocess.CREATE_NO_WINDOW if os.name == "nt" else 0
    started = time.monotonic()
    binary = output / ("environment-probe.exe" if os.name == "nt" else "environment-probe")
    subprocess.run(["go", "build", "-o", str(binary), "./cmd/server"], cwd=source / "environment", env=env, check=True, timeout=300)
    with (output / "python-server.log").open("w", encoding="utf-8") as log, (output / "environment-server.log").open("w", encoding="utf-8") as env_log:
        processes = []
        try:
            processes.append(subprocess.Popen([str(binary)], cwd=source / "environment", env=env,
                                             stdout=env_log, stderr=env_log, creationflags=flags))
            processes.append(subprocess.Popen([sys.executable, "-m", "poligon_intelligence.cli", "serve", "--profile", "integration"],
                                             cwd=ROOT, env=env, stdout=log, stderr=log, creationflags=flags))
            for address in (intelligence_endpoint, environment_endpoint):
                with grpc.insecure_channel(address) as channel:
                    grpc.channel_ready_future(channel).result(timeout=10)
            result = subprocess.run(["go", "test", "-count=1", "-v", "-run", "^TestPublishedIntelligenceProvider$", "./internal/platform"],
                cwd=platform, env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, encoding="utf-8", timeout=300)
            print(result.stdout, end="")
            (output / "go-test.log").write_text(result.stdout, encoding="utf-8")
            report = {"platform_commit": platform_commit, "environment_commit": environment_commit,
                "exported": eligible, "blocked_initial_orders": blocked,
                "result": "passed" if result.returncode == 0 else "failed", "mode": "real",
                "runtime": "Exported scenario -> published Go RemoteValidators -> actual Environment and Python processes",
                "catalog_registered": False, "version_id_source": shared.source,
                "duration_ms": round((time.monotonic() - started) * 1000),
                "go_probe_sha256": hashlib.sha256(fixture.read_bytes()).hexdigest(),
                "full_execution_evaluation_chain": "not_run"}
            (output / "result.json").write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
            if result.returncode:
                raise SystemExit(result.returncode)
        finally:
            for process in reversed(processes):
                process.terminate()
                try:
                    process.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait(timeout=5)


if __name__ == "__main__": main()
