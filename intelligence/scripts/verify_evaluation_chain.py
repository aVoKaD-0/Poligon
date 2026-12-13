"""Disposable native Windows integration stack, using pinned published components.

Actual Platform/PostgreSQL/NATS ACL/MinIO/Runner/Environment/Python worker.
Deterministic HTTP agents are test fixtures. No colleague checkout is modified.
"""
import argparse
import base64
from contextlib import ExitStack, closing
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import sys
import time
import urllib.request

from verify_go_clients import export_component

ROOT = Path(__file__).resolve().parents[1]
PINS = {"platform": "e925ff0bffd38e923fa540f6e8f5222b775cc4fb", "environment": "dd89ab16af83b719a28d393bfcd46d75f4fa12c2",
        "runner": "e20706078cd512d544a27b5da7e4d459e471875b"}


def endpoint():
    with closing(socket.socket()) as sock:
        sock.bind(("127.0.0.1", 0))
        return "127.0.0.1:" + str(sock.getsockname()[1])


def wait_http(url, processes):
    until = time.monotonic() + 30
    while time.monotonic() < until:
        if any(p.poll() is not None for p in processes):
            raise RuntimeError("A test service exited; inspect the local service log")
        try:
            with urllib.request.urlopen(url, timeout=1) as response:
                if response.status == 200: return
        except OSError:
            time.sleep(0.1)
    raise TimeoutError("Test service readiness timeout")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--restart-worker", action="store_true", help="Crash after saving the first result and wait for real NATS redelivery")
    restart = parser.parse_args().restart_worker
    if os.name != "nt":
        raise ValueError("This native helper targets Windows; run documented services separately on other systems")
    pg = Path(os.getenv("POLIGON_TEST_POSTGRES_BIN", r"C:\Program Files\PostgreSQL\19\bin"))
    tools = ROOT / "output/worker-tools"
    for path in (pg/"initdb.exe", tools/"nats-server.exe", tools/"minio.exe"):
        if not path.is_file(): raise ValueError("Missing local test executable: " + path.name)
    run = ROOT / "output/evaluation-chain" / secrets.token_hex(6)
    run.mkdir(parents=True)
    for component, commit in PINS.items(): export_component(commit, component, run/"source")
    source = run/"source"
    # Extend the published Runner test with report/assessment checks, only here.
    test = source/"runner/cmd/runner/integration_test.go"
    original = test.read_text(encoding="utf-8")
    if restart:
        # The real broker waits 30s before redelivery. Extend only the test polling budget.
        original = original.replace("time.Now().Add(20 * time.Second)", "time.Now().Add(60 * time.Second)")
    capture = 'if err := os.WriteFile(filepath.Join(filepath.Dir(os.Getenv("INTELLIGENCE_WORKER_PROBE_REPORT")), tc.name+"-"+kind+".raw"), data, 0600); err != nil { t.Fatal(err) }\n\t\t\t\treturn data'
    if original.count("return data") != 1: raise ValueError("Published artifact download test changed")
    original = original.replace("return data", capture)
    anchor = "\n\t\t})\n\t}\n}\n\nfunc fixture"
    if original.count(anchor) != 1: raise ValueError("Published Runner acceptance fixture changed")
    probe = (ROOT/"tests/go/evaluation_report_probe.go.txt").read_text(encoding="utf-8")
    test.write_text(original.replace(anchor, "\n"+probe+anchor), encoding="utf-8", newline="\n")
    bucket = source/"platform/cmd/intelligence-test-bucket/main.go"
    bucket.parent.mkdir(parents=True)
    bucket.write_bytes((ROOT/"tests/go/worker_bucket.go.txt").read_bytes())
    addresses = {name: endpoint() for name in ("http", "control", "env_http", "env_grpc", "intelligence", "nats", "monitor", "s3", "console", "postgres")}
    passwords = {key: secrets.token_urlsafe(32) for key in ("platform", "runner", "intelligence", "environment", "validator", "pg", "s3")}
    # Separate identities; only Platform/test setup receive DB/S3 credentials.
    base = {key: val for key, val in os.environ.items() if not key.startswith(("PG", "S3_", "MINIO_")) and key != "DATABASE_URL"}
    base.update(GOTOOLCHAIN="local", GOFLAGS="-p=2")
    platform_env = dict(base, APP_ENV="local", HTTP_ADDR=addresses["http"], GRPC_ADDR=addresses["control"],
        PUBLIC_ORIGIN="http://"+addresses["http"],
        DATABASE_URL="postgres://poligon:"+passwords["pg"]+"@"+addresses["postgres"]+"/poligon?sslmode=disable",
        CREDENTIAL_MASTER_KEY=base64.b64encode(secrets.token_bytes(32)).decode(),
        NATS_URL="nats://"+addresses["nats"], NATS_USER="platform", NATS_PASSWORD=passwords["platform"],
        S3_ENDPOINT=addresses["s3"], S3_PUBLIC_ENDPOINT=addresses["s3"], S3_ACCESS_KEY="test-platform", S3_SECRET_KEY=passwords["s3"],
        S3_BUCKET="evaluation-test", S3_TLS="false", RUNNER_SERVICE_TOKEN=passwords["runner"],
        INTELLIGENCE_SERVICE_TOKEN=passwords["intelligence"], ENVIRONMENT_SERVICE_TOKEN=passwords["environment"],
        PLATFORM_SERVICE_TOKEN=passwords["validator"], VALIDATOR_WIRE_MODE="struct-proposal",
        ENVIRONMENT_GRPC_ADDR=addresses["env_grpc"], INTELLIGENCE_GRPC_ADDR=addresses["intelligence"],
        AGENT_ALLOWED_HOSTS="127.0.0.1", ALLOW_PRIVATE_AGENTS="true", OIDC_ISSUER="")
    runner_env = dict(base, RUNNER_MODE="local", RUNNER_NATS_URL="nats://"+addresses["nats"],
        RUNNER_NATS_USER="runner", RUNNER_NATS_PASSWORD=passwords["runner"], RUNNER_DURABLE="evaluation-chain-runner",
        RUNNER_CONTROL_ADDR=addresses["control"], RUNNER_CONTROL_TOKEN=passwords["runner"],
        RUNNER_ENVIRONMENT_URL="http://"+addresses["env_http"], RUNNER_ENVIRONMENT_GRPC_ADDR=addresses["env_grpc"],
        RUNNER_ENVIRONMENT_TOKEN=passwords["runner"], RUNNER_INTELLIGENCE_GRPC_ADDR=addresses["intelligence"],
        RUNNER_INTELLIGENCE_TOKEN=passwords["runner"], RUNNER_UPLOAD_HOSTS=addresses["s3"], RUNNER_SLOTS="1",
        POLIGON_PLATFORM_TEST_URL="http://"+addresses["http"], POLIGON_PLATFORM_TEST_DIR=str(source/"platform"),
        POLIGON_INTELLIGENCE_TEST_DIR=str(ROOT), INTELLIGENCE_WORKER_PROBE_REPORT=str(run/"cases.json"))
    worker_env = dict(base, INTELLIGENCE_CONTROL_ADDR=addresses["control"], INTELLIGENCE_CONTROL_TOKEN=passwords["intelligence"],
        INTELLIGENCE_NATS_URL="nats://"+addresses["nats"], INTELLIGENCE_NATS_PASSWORD=passwords["intelligence"],
        INTELLIGENCE_ARTIFACT_HOSTS=addresses["s3"], INTELLIGENCE_WORKER_DB=str(run/"worker.sqlite3"))
    nats_config = (source/"platform/deploy/nats.conf").read_text()
    nats_config = nats_config.replace("port: 4222", 'listen: "'+addresses["nats"]+'"').replace("http: 8222", 'http: "'+addresses["monitor"]+'"')
    nats_config = nats_config.replace("store_dir: /data", "store_dir: "+json.dumps(str(run/"nats-data")))
    for name in ("platform", "runner", "intelligence"):
        nats_config = nats_config.replace("$NATS_"+name.upper()+"_PASSWORD", '"'+passwords[name]+'"')
    (run/"nats.conf").write_text(nats_config)
    (run/"pg-password").write_text(passwords["pg"])
    processes = []
    flags = subprocess.CREATE_NO_WINDOW
    def command(args, cwd=ROOT, env=base, name="setup", timeout=300):
        with (run/(name+".log")).open("a", encoding="utf-8") as log:
            subprocess.run([str(x) for x in args], cwd=cwd, env=env, stdout=log, stderr=log, check=True, timeout=timeout, creationflags=flags)
    with ExitStack() as stack:
        def start(name, args, env, cwd=ROOT):
            log = stack.enter_context((run/(name+".log")).open("w", encoding="utf-8"))
            process = subprocess.Popen([str(x) for x in args], cwd=cwd, env=env, stdout=log, stderr=log, creationflags=flags)
            processes.append(process)
            return process
        pg_started = False
        try:
            print("Building exact published Platform/Environment test binaries", flush=True)
            platform_binary, env_binary = run/"platform.exe", run/"environment.exe"
            command(["go", "build", "-o", platform_binary, "./cmd/platform"], source/"platform", name="build-platform")
            command(["go", "build", "-o", env_binary, "./cmd/server"], source/"environment", name="build-environment")
            command([pg/"initdb.exe", "-D", run/"pg-data", "-U", "poligon", "--pwfile="+str(run/"pg-password"),
                     "--auth=scram-sha-256", "--no-locale", "-E", "UTF8"], name="initdb")
            command([pg/"pg_ctl.exe", "-D", run/"pg-data", "-l", run/"postgres.log", "-o",
                "-h 127.0.0.1 -p "+addresses["postgres"].split(":")[-1]+" -F", "-w", "start"], name="pg-start")
            pg_started = True
            command([pg/"createdb.exe", "-h", "127.0.0.1", "-p", addresses["postgres"].split(":")[-1], "-U", "poligon", "poligon"],
                env=dict(base, PGPASSWORD=passwords["pg"]), name="createdb")
            start("nats", [tools/"nats-server.exe", "-c", run/"nats.conf"], base)
            start("minio", [tools/"minio.exe", "server", run/"s3-data", "--address", addresses["s3"], "--console-address", addresses["console"]],
                dict(base, MINIO_ROOT_USER="test-platform", MINIO_ROOT_PASSWORD=passwords["s3"]))
            wait_http("http://"+addresses["s3"]+"/minio/health/ready", processes)
            command(["go", "run", "./cmd/intelligence-test-bucket"], source/"platform", platform_env, name="bucket")
            for mode in ("migrate", "seed", "seed-integration"):
                command([platform_binary, mode], source/"platform", platform_env, name=mode)
            start("intelligence-rpc", [sys.executable, "-m", "poligon_intelligence.cli", "serve", "--profile", "integration"],
                dict(base, INTELLIGENCE_BIND=addresses["intelligence"], INTELLIGENCE_DB=str(run/"simulator.sqlite3"),
                     PLATFORM_SERVICE_TOKEN=passwords["validator"], RUNNER_SERVICE_TOKEN=passwords["runner"], INTELLIGENCE_TOKEN="",
                     INTELLIGENCE_SIMULATOR_VERSION_ID="", INTELLIGENCE_EVALUATOR_VERSION_ID="", INTELLIGENCE_CATALOG_PATH=""))
            start("environment", [env_binary], dict(base, ENVIRONMENT_MODE="integration", ENVIRONMENT_HTTP_ADDR=addresses["env_http"],
                ENVIRONMENT_GRPC_ADDR=addresses["env_grpc"], ENVIRONMENT_CONTROL_ADDR=addresses["control"],
                ENVIRONMENT_CONTROL_TOKEN=passwords["environment"], PLATFORM_SERVICE_TOKEN=passwords["validator"], RUNNER_SERVICE_TOKEN=passwords["runner"]))
            start("platform", [platform_binary, "serve"], platform_env, source/"platform")
            wait_http("http://"+addresses["http"]+"/readyz", processes)
            worker_cmd = [sys.executable, "-m", "poligon_intelligence.cli", "worker"]
            crash_cmd = [sys.executable, ROOT/"tests/crash_before_publish.py"]
            worker = start("evaluation-worker", crash_cmd if restart else worker_cmd, worker_env)
            until = time.monotonic()+15
            while "evaluation worker ready" not in (run/"evaluation-worker.log").read_text():
                if processes[-1].poll() is not None or time.monotonic()>until:
                    raise RuntimeError("Evaluation worker did not become ready")
                time.sleep(0.1)
            print("Running real Runner -> registered artifacts -> NATS evaluation -> report", flush=True)
            runner = start("go-chain", ["go", "test", "-count=1", "-v", "-run", "^TestPublishedTextExecution$", "./cmd/runner"],
                           runner_env, source/"runner")
            if restart:
                while worker.poll() is None and runner.poll() is None and time.monotonic() < until + 180:
                    time.sleep(0.1)
                if worker.poll() != 73:
                    raise RuntimeError("Did not reach planned crash before result publication")
                start("restarted-worker", worker_cmd, worker_env)
            runner.communicate(timeout=300)
            if runner.returncode:
                raise RuntimeError("Runner acceptance failed, see go-chain.log")
            cases = json.loads((run/"cases.json").read_text())
            assert [x["verdict"] for x in cases] == ["fail", "pass"]
            result = {"result": "passed", "mode": "real", "pins": PINS, "cases": cases,
                "restart_before_first_publication": restart,
                "http_agents": "deterministic test fixtures", "worker_received_database_or_storage_keys": False,
                "run_directory": str(run)}
            (run/"result.json").write_text(json.dumps(result, indent=2)+"\n")
            (ROOT/"output/evaluation-chain/latest-result.json").write_text(json.dumps(result, indent=2)+"\n")
            print(json.dumps(result), flush=True)
        except Exception:
            print("Shared probe did not pass; logs: "+str(run), flush=True)
            raise
        finally:
            for process in reversed(processes):
                process.terminate()
                try: process.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    process.kill(); process.wait(timeout=5)
            if pg_started:
                command([pg/"pg_ctl.exe", "-D", run/"pg-data", "-m", "immediate", "-w", "stop"], name="pg-stop")


if __name__ == "__main__": main()
