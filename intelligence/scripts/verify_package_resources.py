"""Verify that an ordinary wheel contains the exact pinned runtime catalog files."""
from contextlib import redirect_stdout
import hashlib
import io
import json
import os
from pathlib import Path
import zipfile

from setuptools.build_meta import build_wheel

ROOT = Path(__file__).resolve().parents[1]


def main():
    os.chdir(ROOT)
    output = ROOT / "output/wheels"
    output.mkdir(parents=True, exist_ok=True)
    with redirect_stdout(io.StringIO()) as log:
        wheel = build_wheel(str(output))
    (output / "build.log").write_text(log.getvalue(), encoding="utf-8")
    resources = []
    with zipfile.ZipFile(output / wheel) as archive:
        for path in sorted((ROOT / "src/poligon_intelligence").glob("*/*.json")):
            expected = path.read_bytes()
            resource = path.relative_to(ROOT / "src/poligon_intelligence").as_posix()
            actual = archive.read("poligon_intelligence/" + resource)
            if actual != expected:
                raise ValueError("packaged catalog bytes differ from pinned resources")
            resources.append({"resource": resource, "sha256": hashlib.sha256(actual).hexdigest()})
        for binding in ("tester_pb2", "tester_pb2_grpc"):
            archive.getinfo(f"poligon/tester/v2/{binding}.py")
    if len(resources) != 7:
        raise ValueError("expected three catalog resources, tester schemas and three worker schemas")
    result = {"result": "passed", "wheel": wheel, "resources": resources}
    (output / "verification.json").write_text(json.dumps(result, indent=2) + "\n", encoding="utf-8")
    print(json.dumps(result))


if __name__ == "__main__": main()
