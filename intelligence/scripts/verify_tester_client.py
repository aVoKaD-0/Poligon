"""Published Go client against loopback Python fixtures or local analysis and planning."""
import argparse
import os
from pathlib import Path
import secrets
import subprocess
import tempfile

from generate_tester_contracts import PLATFORM, ROOT, blob
from poligon_intelligence.grpc_server import build_server
from poligon_intelligence.rpc_config import RpcConfig
from poligon_intelligence.service import Intelligence, Store
from poligon_intelligence.tester_service import METHODS, TesterService, decode


def example(method):
    raw = blob("fixtures/v22/" + method + "Input.json")
    expected = decode(raw, method + "Input")
    output = decode(blob("fixtures/v22/" + method + "Output.json"), method + "Output")

    def reply(data, task):
        if data != expected:
            raise ValueError("This test accepts only the contract example")
        return output

    return reply


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--analyzer", action="store_true", help="Exercise all six local tester handlers")
    args = parser.parse_args()
    (ROOT / "output").mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(dir=ROOT / "output") as tmp:
        target = Path(tmp)
        for name in ["go.mod", "go.sum", "gen/testerv2/tester.pb.go", "gen/testerv2/tester_grpc.pb.go",
                     *["contracts/fixtures/v22/" + m + part + ".json" for m in METHODS for part in ("Input", "Output")]]:
            path = target / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(subprocess.check_output(["git", "show", PLATFORM + ":platform/" + name], cwd=ROOT))
        probe = "analyzer_probe_test.go.txt" if args.analyzer else "tester_probe_test.go.txt"
        (target / "gen/testerv2/probe_test.go").write_bytes((ROOT / "tests/go" / probe).read_bytes())
        cfg = RpcConfig(profile="integration", platform_token=secrets.token_hex(), runner_token=secrets.token_hex())
        token = secrets.token_hex()
        if args.analyzer:
            from poligon_intelligence.analyzer import HANDLERS
            from poligon_intelligence.planner import HANDLERS as planner_handlers
            from poligon_intelligence.findings import explain_findings
            handlers = {**HANDLERS, **planner_handlers, "ExplainFindings": explain_findings}
        else:
            handlers = {m: example(m) for m in METHODS}
        tester = TesterService(token, target / "jobs.db", handlers)
        server = build_server(Intelligence(Store(target / "sim.db")), config=cfg, tester=tester)
        port = server.add_insecure_port("127.0.0.1:0")
        server.start()
        try:
            print("Local tester handlers" if args.analyzer else "G0 only: real gRPC transport, fixture responses", flush=True)
            subprocess.run(["go", "test", "-count=1", "-v", "-run", "^TestTesterContract$", "./gen/testerv2"],
                           cwd=target, check=True, timeout=240, env=dict(os.environ, GOTOOLCHAIN="local",
                           TESTER_SERVICE_TOKEN=token, TESTER_ENDPOINT=f"127.0.0.1:{port}"))
        finally:
            server.stop(0).wait()


if __name__ == "__main__":
    main()
