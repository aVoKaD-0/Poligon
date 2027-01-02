"""G0 only: real published Go client, loopback Python server, exact fixture handlers."""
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
    (ROOT / "output").mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(dir=ROOT / "output") as tmp:
        target = Path(tmp)
        for name in ["go.mod", "go.sum", "gen/testerv2/tester.pb.go", "gen/testerv2/tester_grpc.pb.go",
                     *["contracts/fixtures/v22/" + m + part + ".json" for m in METHODS for part in ("Input", "Output")]]:
            path = target / name
            path.parent.mkdir(parents=True, exist_ok=True)
            path.write_bytes(subprocess.check_output(["git", "show", PLATFORM + ":platform/" + name], cwd=ROOT))
        (target / "gen/testerv2/probe_test.go").write_bytes((ROOT / "tests/go/tester_probe_test.go.txt").read_bytes())
        cfg = RpcConfig(profile="integration", platform_token=secrets.token_hex(), runner_token=secrets.token_hex())
        token = secrets.token_hex()
        tester = TesterService(token, target / "jobs.db", {m: example(m) for m in METHODS})
        server = build_server(Intelligence(Store(target / "sim.db")), config=cfg, tester=tester)
        port = server.add_insecure_port("127.0.0.1:0")
        server.start()
        try:
            print("G0 only: real gRPC transport, fixture responses", flush=True)
            subprocess.run(["go", "test", "-count=1", "-v", "-run", "^TestTesterContract$", "./gen/testerv2"],
                           cwd=target, check=True, timeout=240, env=dict(os.environ, GOTOOLCHAIN="local",
                           TESTER_SERVICE_TOKEN=token, TESTER_ENDPOINT=f"127.0.0.1:{port}"))
        finally:
            server.stop(0).wait()


if __name__ == "__main__":
    main()
