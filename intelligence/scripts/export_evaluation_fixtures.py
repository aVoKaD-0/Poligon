"""Publish synthetic-data examples from the passed disposable shared probe only."""
import hashlib
import json
from pathlib import Path
import sqlite3

ROOT = Path(__file__).resolve().parents[1]


def main():
    result = json.loads((ROOT/"output/evaluation-chain/latest-result.json").read_text())
    if result["result"] != "passed": raise ValueError("A passed real shared probe is required")
    run = Path(result["run_directory"])
    dest = ROOT/"contracts/fixtures/evaluation"
    dest.mkdir(parents=True, exist_ok=True)
    hashes = {}
    def write(path, raw):
        (dest/path).parent.mkdir(parents=True, exist_ok=True)
        (dest/path).write_bytes(raw)
        hashes[path] = hashlib.sha256(raw).hexdigest()
    with sqlite3.connect(run/"worker.sqlite3") as connection:
        jobs = connection.execute("SELECT data FROM jobs ORDER BY rowid").fetchall()
    if len(jobs) != 2: raise ValueError("Expected the two published acceptance cases")
    for (data,) in jobs:
        state = json.loads(data)
        if state["terminal"]["kind"] != "completed": raise ValueError("Probe did not complete")
        assessment = json.loads(state["uploads"]["assessment"]["raw"])
        case = {"fail": "buggy", "pass": "fixed"}[assessment["verdict"]]
        for name in ("assessment", "journal", "audit", "provenance"):
            upload = state["uploads"][name]
            raw = upload["raw"].encode()
            if hashlib.sha256(raw).hexdigest() != upload["ref"]["sha256"]:
                raise ValueError("Registered fixture checksum differs")
            write(case+"/"+name+".json", raw)
        write(case+"/completed-envelope.json", state["terminal"]["raw"].encode())
        for kind in ("environment_snapshot", "environment_audit", "conversation", "tool_calls"):
            write(case+"/source-"+kind+(".json" if kind=="environment_snapshot" else ".ndjson"),
                  (run/(case+"-"+kind+".raw")).read_bytes())
    info = {"schema_version": 1, "test_only": True, "origin": "Actual disposable shared probe with deterministic HTTP test agents",
        "registry_scope": "IDs were registered only in the discarded local test database, not in an arbitrary target registry",
        "source_manifest_bytes_included": False, "pins": result["pins"], "cases": result["cases"], "file_sha256": hashes}
    (dest/"fixture-info.json").write_text(json.dumps(info, ensure_ascii=False, indent=2)+"\n", encoding="utf-8", newline="\n")
    print(json.dumps({"exported_test_files": len(hashes), "case_verdicts": [r["verdict"] for r in result["cases"]]}))


if __name__ == "__main__": main()
