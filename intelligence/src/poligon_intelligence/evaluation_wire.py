"""Published Platform evaluation envelope, JCS hashes and artifact boundaries."""
from datetime import datetime, timezone
import hashlib
from importlib.resources import files
from typing import Literal

import jsonschema
from pydantic import Field
import rfc8785

from .models import ID, SHA, Model, Scope, dumps, loads


class ContractError(ValueError):
    pass


def sha(raw: bytes) -> str:
    return hashlib.sha256(raw).hexdigest()


def canonical_hash(value) -> str:
    return sha(rfc8785.dumps(value))


def timestamp(value: str) -> datetime:
    if not isinstance(value, str):
        raise ContractError("Timestamp must be a string")
    result = datetime.fromisoformat(value.replace("Z", "+00:00"))
    if result.tzinfo is None:
        raise ContractError("Timestamp must include a timezone")
    return result


def utc_text() -> str:
    return datetime.now(timezone.utc).isoformat().replace("+00:00", "Z")


def validate_document(name, value):
    schema = loads(files("poligon_intelligence").joinpath("worker_contracts", name + ".json").read_bytes())
    try:
        jsonschema.Draft202012Validator(schema, format_checker=jsonschema.FormatChecker()).validate(value)
    except jsonschema.ValidationError as error:
        raise ContractError("Published " + name + " schema rejected the material") from error


class ArtifactRef(Model):
    artifact_id: ID
    sha256: SHA
    size_bytes: str = Field(pattern=r"^(0|[1-9][0-9]*)$")
    mime: str = Field(min_length=1, max_length=200)
    kind: str

    def checked(self, kind, mime):
        if self.kind != kind or self.mime != mime or int(self.size_bytes) > 16 * 1024 * 1024:
            raise ContractError("Unsupported artifact kind, MIME or size")
        return self


class EvaluationPayload(Model):
    evaluation_id: ID
    manifest_ref: ArtifactRef
    manifest_sha256: SHA
    evaluator_version_id: ID


class EvaluationJob(Scope):
    schema_version: Literal[1]
    message_id: ID
    producer_event_id: ID
    type: Literal["evaluation.execute.v1"]
    producer: Literal["platform"]
    occurred_at: str
    correlation_id: ID
    causation_id: ID | None = None
    traceparent: str = ""
    payload: EvaluationPayload

    @classmethod
    def parse(cls, raw):
        if len(raw) > 64 * 1024:
            raise ContractError("Command exceeds published envelope limit")
        job = cls.model_validate(loads(raw))
        timestamp(job.occurred_at)
        if job.correlation_id != job.run_id or job.payload.manifest_sha256 != job.payload.manifest_ref.sha256:
            raise ContractError("Command correlation or manifest hash mismatch")
        job.payload.manifest_ref.checked("execution_manifest", "application/json")
        return job

    @property
    def scope(self):
        return Scope(**{key: getattr(self, key) for key in Scope.model_fields})

    @property
    def key(self):
        return self.scope.key() + "/" + self.payload.evaluation_id

    def terminal(self, kind, event_id, payload):
        return dumps({**self.scope.model_dump(), "schema_version": 1, "message_id": event_id,
            "producer_event_id": event_id, "type": "evaluation." + kind + ".v1", "producer": "intelligence",
            "occurred_at": utc_text(), "correlation_id": self.run_id, "causation_id": self.message_id,
            "traceparent": self.traceparent, "payload": {"evaluation_id": self.payload.evaluation_id, **payload}}).encode()
