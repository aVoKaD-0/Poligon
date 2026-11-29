"""Real published Go consumer -> actual Python integration-profile process.

Exports pinned Platform into ignored output, adds only a verification fixture there,
and uses its existing RemoteValidators/canonical code and dependencies unchanged.
No database, storage, NATS or shared-catalog registration is claimed by this probe.
"""
from contextlib import closing
import hashlib
import io
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import sys
import tarfile
import time

import grpc

ROOT = Path(__file__).resolve().parents[1]
PLATFORM = "2fe2700620c946e236377c79886e511743d7608c"


def main():
    output = ROOT / "output/go-clients"
    source = output / PLATFORM
    source.mkdir(parents=True, exist_ok=True)
    archive = subprocess.check_output(["git", "archive", PLATFORM, "platform"], cwd=ROOT.parent)
    with tarfile.open(fileobj=io.BytesIO(archive)) as files:
        files.extractall(source, filter="data")
    platform = source / "platform"
    fixture = ROOT / "tests/go/platform_provider_probe_test.go.txt"
    (platform / "internal/platform/intelligence_provider_probe_test.go").write_bytes(fixture.read_bytes())
    with closing(socket.socket()) as s:
        s.bind(("127.0.0.1", 0))
        port = s.getsockname()[1]
    endpoint = f"127.0.0.1:{port}"
    ids = json.loads((ROOT / "contracts/fixtures/integration/fixture-info.json").read_text())["version_ids"]
    env = dict(os.environ, INTELLIGENCE_PROFILE="integration", INTELLIGENCE_TOKEN="",
        INTELLIGENCE_BIND=endpoint, INTELLIGENCE_DB=str(output / f"probe-{secrets.token_hex(8)}.sqlite3"),
        PLATFORM_SERVICE_TOKEN=secrets.token_urlsafe(32), RUNNER_SERVICE_TOKEN=secrets.token_urlsafe(32),
        INTELLIGENCE_SIMULATOR_VERSION_ID=ids["simulator"], INTELLIGENCE_EVALUATOR_VERSION_ID=ids["evaluator"],
        INTELLIGENCE_PROBE_ENDPOINT=endpoint, INTELLIGENCE_PROBE_FIXTURES=str(ROOT / "contracts/fixtures/integration"),
        INTELLIGENCE_PROBE_DEFINITIONS=str(ROOT / "contracts/capabilities.v1.json"), GOTOOLCHAIN="local")
    flags = subprocess.CREATE_NO_WINDOW if os.name == "nt" else 0
    started = time.monotonic()
    with (output / "python-server.log").open("w", encoding="utf-8") as log:
        process = subprocess.Popen([sys.executable, "-m", "poligon_intelligence.cli", "serve", "--profile", "integration"],
            cwd=ROOT, env=env, stdout=log, stderr=log, creationflags=flags)
        try:
            with grpc.insecure_channel(endpoint) as channel:
                grpc.channel_ready_future(channel).result(timeout=10)
            result = subprocess.run(["go", "test", "-count=1", "-v", "-run", "^TestPublishedIntelligenceProvider$", "./internal/platform"],
                cwd=platform, env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, encoding="utf-8", timeout=300)
            print(result.stdout, end="")
            (output / "go-test.log").write_text(result.stdout, encoding="utf-8")
            report = {"platform_commit": PLATFORM, "result": "passed" if result.returncode == 0 else "failed", "mode": "real",
                "runtime": "Go RemoteValidators and dynamic protobuf client -> Python server process",
                "catalog_registered": False, "fixture_version_ids_only": True,
                "duration_ms": round((time.monotonic() - started) * 1000),
                "go_probe_sha256": hashlib.sha256(fixture.read_bytes()).hexdigest(),
                "full_execution_evaluation_chain": "not_run"}
            (output / "result.json").write_text(json.dumps(report, indent=2) + "\n", encoding="utf-8")
            if result.returncode:
                raise SystemExit(result.returncode)
        finally:
            process.terminate()
            try:
                process.wait(timeout=5)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait(timeout=5)


if __name__ == "__main__": main()
