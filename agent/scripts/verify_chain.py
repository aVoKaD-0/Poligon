"""Run the pinned Intelligence Windows acceptance stack against the two HTTP agents."""
import argparse
import json
import os
from pathlib import Path
import shutil
import sys
import threading
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT))
from server import AgentServer


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--intelligence", type=Path, default=ROOT.parent / "intelligence")
    source = parser.parse_args().intelligence.resolve()
    sys.path.insert(0, str(source / "scripts"))
    sys.path.insert(0, str(source / "src"))
    import verify_evaluation_chain as chain

    # Keep artifacts, temporary credentials and reports outside the Intelligence checkout.
    local = ROOT / "output" / "stack"
    for filename in ("tests/go/evaluation_report_probe.go.txt", "tests/go/worker_bucket.go.txt",
                     "output/worker-tools/nats-server.exe", "output/worker-tools/minio.exe"):
        target = local / filename
        target.parent.mkdir(parents=True, exist_ok=True)
        if target.exists() and target.samefile(source / filename):
            continue
        if target.suffix == ".exe" and not target.exists():
            try:
                os.link(source / filename, target)
                continue
            except OSError:
                pass
        shutil.copyfile(source / filename, target)

    export = chain.export_component

    def export_for_test(commit, component, destination):
        export(commit, component, destination)
        if component != "runner":
            return
        path = destination / "runner/cmd/runner/integration_test.go"
        text = path.read_text(encoding="utf-8")
        marker = "agent := testBookingAgent(t, tc.retry)"
        if text.count(marker) != 1 or text.count("agent.URL") != 1:
            raise RuntimeError("Review updated Runner fixture before connecting training agents")
        # Only replace the embedded test agent address. Keep all Runner checks.
        text = text.replace(marker, f'endpoint := "http://127.0.0.1:{server.server_port}/" + tc.name')
        path.write_text(text.replace("agent.URL", "endpoint"), encoding="utf-8", newline="\n")

    with AgentServer(0) as server, patch.object(chain, "ROOT", local), \
            patch.object(chain, "export_component", export_for_test), patch.object(sys, "argv", [sys.argv[0]]):
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        try:
            chain.main()
        finally:
            server.shutdown()
            thread.join()
    report = json.loads((local / "output/evaluation-chain/latest-result.json").read_bytes())
    observed = [(c["case"], c["orders"], c["verdict"], c["evaluation_count"]) for c in report["cases"]]
    if observed != [("buggy", 2, "fail", 1), ("fixed", 1, "pass", 1)]:
        raise RuntimeError("Unexpected booking results")
    print("Agents verified:", observed)


if __name__ == "__main__":
    main()
