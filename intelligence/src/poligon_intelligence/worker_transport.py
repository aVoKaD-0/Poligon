"""Local integration Control and signed storage transport; no storage credentials."""
import asyncio
import base64
from dataclasses import dataclass
from datetime import datetime, timezone
from http.client import HTTPException
import os
import urllib.request
from urllib.parse import urlsplit

import grpc
from google.protobuf.json_format import MessageToDict
from poligon.control.v1 import control_pb2 as pb, control_pb2_grpc as rpc

from .evaluation_wire import ArtifactRef, ContractError, sha, timestamp


class LeaseLost(Exception):
    pass


class Cancellation(Exception):
    pass


class DependencyError(Exception):
    pass


@dataclass(frozen=True)
class WorkerConfig:
    control: str
    token: str
    nats_url: str
    nats_password: str
    hosts: tuple[str, ...]
    database: str
    durable: str = "intelligence-evaluation-v1"

    @classmethod
    def from_environment(cls):
        value = cls(os.getenv("INTELLIGENCE_CONTROL_ADDR", "127.0.0.1:9090"),
            os.getenv("INTELLIGENCE_CONTROL_TOKEN", ""), os.getenv("INTELLIGENCE_NATS_URL", "nats://127.0.0.1:4222"),
            os.getenv("INTELLIGENCE_NATS_PASSWORD", ""),
            tuple(x.strip().lower() for x in os.getenv("INTELLIGENCE_ARTIFACT_HOSTS", "127.0.0.1:9000").split(",") if x.strip()),
            os.getenv("INTELLIGENCE_WORKER_DB", "output/evaluation-worker.sqlite3"),
            os.getenv("INTELLIGENCE_NATS_DURABLE", "intelligence-evaluation-v1"))
        control, broker = urlsplit("http://" + value.control), urlsplit(value.nats_url)
        if (control.hostname not in {"127.0.0.1", "localhost", "::1"} or control.port is None
                or control.username or control.password or control.path or control.query or control.fragment
                or broker.scheme != "nats" or broker.hostname not in {"127.0.0.1", "localhost", "::1"}
                or broker.username or broker.password or broker.path or broker.query or broker.fragment):
            raise ValueError("Worker v1 requires explicit local integration endpoints")
        if not value.token.strip() or not value.nats_password or not value.hosts or not value.durable:
            raise ValueError("Worker requires Control credential, NATS password, artifact hosts and durable")
        return value


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        raise ContractError("Signed storage redirects are forbidden")


class ControlClient:
    def __init__(self, config, worker_id):
        self.config, self.worker_id = config, worker_id
        self.channel = grpc.aio.insecure_channel(config.control)
        self.stub = rpc.ControlServiceStub(self.channel)
        self.http = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())

    async def close(self):
        await self.channel.close()

    async def call(self, method, request):
        return await getattr(self.stub, method)(request, timeout=3,
            metadata=(("authorization", "Bearer " + self.config.token),))

    def lease_request(self, job, lease=""):
        return pb.LeaseRequest(context=pb.ExecutionContext(**job.scope.model_dump()), worker_id=self.worker_id,
            evaluation_id=job.payload.evaluation_id, lease_id=lease)

    def artifact_request(self, job, lease, **fields):
        return pb.ArtifactRequest(context=pb.ExecutionContext(**job.scope.model_dump()), worker_id=self.worker_id,
            evaluation_id=job.payload.evaluation_id, lease_id=lease, producer="intelligence", **fields)

    def check_url(self, url, expires):
        parsed = urlsplit(url)
        if (parsed.scheme not in {"http", "https"} or parsed.netloc.lower() not in self.config.hosts
                or parsed.username or parsed.password or parsed.fragment
                or timestamp(expires) <= datetime.now(timezone.utc)):
            raise ContractError("Untrusted or expired signed storage URL")

    def transfer(self, url, method, data=None, headers=None, size=0):
        request = urllib.request.Request(url, data=data, headers=headers or {}, method=method)
        try:
            with self.http.open(request, timeout=3) as response:
                if method == "GET":
                    result = response.read(size + 1)
                    if len(result) != size:
                        raise ContractError("Downloaded artifact size mismatch")
                    return result
                response.read(4096)
        except ContractError:
            raise
        except (OSError, ValueError, HTTPException) as error:
            # Never include signed URLs, query strings or source payloads in logs.
            raise DependencyError("Signed storage transfer failed") from error

    async def fetch(self, job, guard, ref):
        guard.check()
        response = await self.call("ResolveArtifact", self.artifact_request(job, guard.lease,
            artifact_ref=pb.ArtifactRef(**{**ref.model_dump(), "size_bytes": int(ref.size_bytes)})))
        guard.check()
        actual = ArtifactRef.model_validate(MessageToDict(response.artifact_ref, preserving_proto_field_name=True,
                                                         always_print_fields_with_no_presence=True))
        if actual != ref:
            raise ContractError("Resolved registry metadata differs from source reference")
        self.check_url(response.signed_url, response.expires_at)
        raw = await asyncio.to_thread(self.transfer, response.signed_url, "GET", size=int(ref.size_bytes))
        guard.check()
        if sha(raw) != ref.sha256:
            raise ContractError("Downloaded artifact SHA mismatch")
        return raw

    async def register(self, job, guard, state, name, raw, kind="diagnostics"):
        guard.check()
        if len(raw) > 16 * 1024 * 1024:
            raise ContractError("Derived artifact exceeds JSON material limit")
        entries = state.data.setdefault("uploads", {})
        entry = entries.setdefault(name, {"sha256": sha(raw), "raw": raw.decode("utf-8"), "kind": kind})
        if entry["sha256"] != sha(raw) or entry["raw"].encode() != raw or entry["kind"] != kind:
            raise ContractError("Evaluation retry changed prepared artifact bytes")
        if "ref" in entry:
            return ArtifactRef.model_validate(entry["ref"])
        state.save()
        metadata = dict(kind=kind, mime="application/json", sha256=sha(raw), size_bytes=len(raw))
        if "grant" not in entry:
            grant = await self.call("PrepareArtifactUpload", self.artifact_request(job, guard.lease, **metadata))
            guard.check()
            entry["grant"] = MessageToDict(grant, preserving_proto_field_name=True)
            state.save()  # Persist original upload ID/metadata before PUT or Register.
        grant = entry["grant"]
        guard.check()
        if not entry.get("put"):
            self.check_url(grant["signed_url"], grant["expires_at"])
            required = {key.lower(): val for key, val in grant["required_headers"].items()}
            if required != {"content-type": "application/json", "content-length": str(len(raw)),
                            "x-amz-checksum-sha256": base64.b64encode(bytes.fromhex(sha(raw))).decode()}:
                raise ContractError("Unsupported or mismatched signed PUT headers")
            await asyncio.to_thread(self.transfer, grant["signed_url"], "PUT", raw, grant["required_headers"])
            guard.check()
            entry["put"] = True
            state.save()
        request = self.artifact_request(job, guard.lease,
            upload_id=grant["upload_id"], object_key=grant["object_key"], **metadata)
        for attempt in range(2):
            guard.check()
            try:
                registered = await self.call("RegisterArtifact", request)
                break
            except (grpc.RpcError, OSError) as error:
                if attempt or (isinstance(error, grpc.RpcError) and
                    error.code() not in {grpc.StatusCode.UNAVAILABLE, grpc.StatusCode.DEADLINE_EXCEEDED}):
                    raise
                guard.check()
                await asyncio.sleep(0.1)
        guard.check()
        ref = ArtifactRef.model_validate(MessageToDict(registered.artifact_ref, preserving_proto_field_name=True,
                                                     always_print_fields_with_no_presence=True))
        ref.checked(kind, "application/json")
        if ref.sha256 != sha(raw) or int(ref.size_bytes) != len(raw):
            raise ContractError("Registered artifact metadata mismatch")
        entry["ref"] = ref.model_dump()
        # Signed upload URL is no longer needed after registration.
        entry.pop("grant", None)
        state.save()
        return ref
