"""Fetch pinned upstream test binaries into ignored output; verify publisher SHA256."""
import hashlib
import json
import os
from pathlib import Path
import subprocess
import urllib.request
import zipfile

ROOT = Path(__file__).resolve().parents[1] / "output/worker-tools"


def get(url):
    with urllib.request.urlopen(url, timeout=60) as response:
        return response.read()


def main():
    ROOT.mkdir(parents=True, exist_ok=True)
    nats = "nats-server-v2.11.9-windows-amd64.zip"
    nats_root = "https://github.com/nats-io/nats-server/releases/download/v2.11.9/"
    for name, url, sums in ((nats, nats_root + nats, nats_root + "SHA256SUMS"),):
        checksums = get(sums).decode()
        expected = next(line.split()[0] for line in checksums.splitlines() if line.split()[-1].lstrip("*") == name)
        path = ROOT / name
        if not path.exists() or hashlib.sha256(path.read_bytes()).hexdigest() != expected:
            path.write_bytes(get(url))
        if hashlib.sha256(path.read_bytes()).hexdigest() != expected:
            raise ValueError("Publisher binary checksum mismatch")
        print(name + " SHA256 verified: " + expected, flush=True)
        if name.endswith(".zip"):
            with zipfile.ZipFile(path) as archive:
                target = next(x for x in archive.namelist() if x.endswith("/nats-server.exe"))
                (ROOT / "nats-server.exe").write_bytes(archive.read(target))
    # The publisher's binary archive was unavailable. Go resolves this immutable
    # official source tag through its checksum database, rather than a mirror binary.
    version = "v0.0.0-20250422221226-0d7408fc9969"
    minio = ROOT / "minio.exe"
    def build_info():
        return subprocess.check_output(["go", "version", "-m", str(minio)], text=True)
    if not minio.is_file() or "github.com/minio/minio\t"+version not in build_info():
        subprocess.run(["go", "install", "github.com/minio/minio@"+version], check=True,
            env=dict(os.environ, GOBIN=str(ROOT), GOTOOLCHAIN="local", GOFLAGS="-p=2"))
    info = build_info()
    if "github.com/minio/minio\t"+version not in info:
        raise ValueError("MinIO binary is not built from the pinned official source")
    (ROOT/"minio-build-info.txt").write_text(info)
    result = {"nats_version": "2.11.9", "nats_executable_sha256": hashlib.sha256((ROOT/"nats-server.exe").read_bytes()).hexdigest(),
        "minio_source": "github.com/minio/minio@"+version, "minio_executable_sha256": hashlib.sha256(minio.read_bytes()).hexdigest()}
    (ROOT/"tools.json").write_text(json.dumps(result, indent=2)+"\n")
    print(json.dumps(result))


if __name__ == "__main__": main()
