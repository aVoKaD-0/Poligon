"""Generate the v2 bindings and minimal runtime schemas from immutable Git blobs."""
import hashlib
import json
from pathlib import Path
import re
import subprocess

from grpc_tools import protoc

ROOT = Path(__file__).resolve().parents[1]
PLATFORM = "e338ca9810d2b9f14db6cf6bc81626e87e0d9406"


def blob(path):
    return subprocess.check_output(["git", "show", f"{PLATFORM}:platform/contracts/{path}"], cwd=ROOT)


def main():
    name = "poligon/tester/v2/tester.proto"
    proto = blob("proto/" + name)
    spec = blob("openapi/platform.v2.json")
    schemas = json.loads(spec)["components"]["schemas"]
    methods = re.findall(r"rpc (\w+)\(Task\) returns \(Result\)", proto.decode())
    if len(methods) != 6:
        raise ValueError("Check TesterService revision")
    examples = ROOT / "contracts/fixtures/tester"
    examples.mkdir(parents=True, exist_ok=True)
    subset = {}
    pending = [m + suffix for m in methods for suffix in ("Input", "Output")]
    for key in pending:
        (examples / (key + ".json")).write_bytes(blob("fixtures/v22/" + key + ".json"))
    while pending:
        key = pending.pop()
        if key in subset:
            continue
        subset[key] = schemas[key]
        for ref in re.findall(r'"\$ref": "([^"]+)"', json.dumps(schemas[key])):
            if not ref.startswith("#/components/schemas/"):
                raise ValueError("Unexpected remote schema dependency")
            pending.append(ref.split("/")[-1])
    doc = {"components": {"schemas": subset}, "x-platform": PLATFORM,
           "x-openapi-sha256": hashlib.sha256(spec).hexdigest(),
           "x-proto-sha256": hashlib.sha256(proto).hexdigest()}
    path = ROOT / "src/poligon_intelligence/data/tester.v2.json"
    path.write_text(json.dumps(doc, sort_keys=True, ensure_ascii=False, indent=2) + "\n",
                    encoding="utf-8", newline="\n")
    base = ROOT / "contracts/proto"
    (base / name).parent.mkdir(parents=True, exist_ok=True)
    (base / name).write_bytes(proto)
    if protoc.main(["protoc", f"-I{base}", f"--python_out={ROOT/'src'}",
                    f"--grpc_python_out={ROOT/'src'}", name]):
        raise RuntimeError("protobuf generation failed")
    print(f"{len(methods)} operations, {len(subset)} schemas")


if __name__ == "__main__":
    main()
