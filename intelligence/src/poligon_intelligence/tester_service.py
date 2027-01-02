"""Platform-only TesterService v2. Contract layer for local, cost-free handlers."""
from collections.abc import Callable
from contextlib import closing, contextmanager
from dataclasses import dataclass
from functools import lru_cache
import hashlib
import hmac
from importlib.resources import files
from pathlib import Path
import sqlite3
import time
from uuid import UUID

import grpc
from jsonschema import Draft202012Validator, FormatChecker

from poligon.tester.v2 import tester_pb2 as pb, tester_pb2_grpc as rpc
from .models import dumps, loads

LIMIT = 4 * 1024 * 1024
METHODS = tuple(m.name for m in pb.DESCRIPTOR.services_by_name["TesterService"].methods
                if m.input_type == pb.Task.DESCRIPTOR)


def digest(raw):
    return hashlib.sha256(raw).hexdigest()


@lru_cache
def validator(name):
    if name not in {m + suffix for m in METHODS for suffix in ("Input", "Output")}:
        raise ValueError("Unknown schema")
    schemas = loads(files("poligon_intelligence").joinpath("data/tester.v2.json").read_bytes())
    return Draft202012Validator({**schemas, "$ref": "#/components/schemas/" + name},
                                format_checker=FormatChecker())


def decode(raw, schema):
    value = loads(raw.decode("utf-8"))
    dumps(value).encode("utf-8")  # reject unpaired Unicode surrogates
    error = next(validator(schema).iter_errors(value), None)
    if error is not None:
        raise ValueError("Schema mismatch")
    return value


class Rejection(Exception):
    def __init__(self, code, reason):
        self.code, self.reason = code, reason
        super().__init__(reason)


@dataclass(frozen=True)
class LocalTask:
    project_id: str
    job_id: str
    deadline_ms: int
    check_active: Callable[[], None]


class Jobs:
    """One durable result per scoped job. Never store raw inputs or credentials."""
    def __init__(self, path):
        self.path = Path(path)
        self.path.parent.mkdir(parents=True, exist_ok=True)
        with self.transaction() as db:
            db.execute("""CREATE TABLE IF NOT EXISTS tester_jobs(
                project TEXT, job TEXT, method TEXT, sha TEXT, status TEXT NOT NULL,
                result BLOB, spent INTEGER NOT NULL DEFAULT 0,
                PRIMARY KEY(project,job))""")

    @contextmanager
    def transaction(self):
        with closing(sqlite3.connect(self.path, timeout=2)) as db, db:
            db.execute("BEGIN IMMEDIATE")
            yield db

    def begin(self, key, method, sha):
        with self.transaction() as db:
            row = db.execute("SELECT method,sha,status,result FROM tester_jobs WHERE project=? AND job=?", key).fetchone()
            if row:
                if row[0] and row[:2] != (method, sha):
                    raise Rejection(grpc.StatusCode.ALREADY_EXISTS, "Job identity conflict")
                if row[2] == "cancelled":
                    raise Rejection(grpc.StatusCode.CANCELLED, "Cancelled job")
                if row[2] == "complete":
                    return pb.Result.FromString(row[3])
                if row[2] == "retry":
                    db.execute("UPDATE tester_jobs SET status='running' WHERE project=? AND job=?", key)
                    return
                # Interrupted work is never billed or dispatched again implicitly.
                raise Rejection(grpc.StatusCode.UNAVAILABLE, "Job pending or interrupted")
            db.execute("INSERT INTO tester_jobs(project,job,method,sha,status) VALUES(?,?,?,?,'running')",
                       (*key, method, sha))

    def cancelled(self, key):
        with closing(sqlite3.connect(self.path)) as db:
            return db.execute("SELECT status FROM tester_jobs WHERE project=? AND job=?", key).fetchone() == ("cancelled",)

    def cancel(self, key):
        with self.transaction() as db:
            return bool(db.execute("""INSERT INTO tester_jobs(project,job,status) VALUES(?,?,'cancelled')
                ON CONFLICT(project,job) DO UPDATE SET status='cancelled' WHERE status!='complete'""", key).rowcount)

    def finish(self, key, result):
        with self.transaction() as db:
            if not db.execute("""UPDATE tester_jobs SET status='complete',result=?,spent=?
                    WHERE project=? AND job=? AND status='running'""",
                    (result.SerializeToString(), result.spent_minor, *key)).rowcount:
                raise Rejection(grpc.StatusCode.CANCELLED, "Cancelled job")

    def release(self, key):
        # Only local, side-effect-free handlers can be retried after a known failure.
        with self.transaction() as db:
            db.execute("UPDATE tester_jobs SET status='retry' WHERE project=? AND job=? AND status='running'", key)


class TesterService(rpc.TesterServiceServicer):
    def __init__(self, token, database, handlers):
        if not token or not token.isascii() or not token.isprintable() or token.strip() != token:
            raise ValueError("Dedicated TESTER_SERVICE_TOKEN required")
        self._credential = ("Bearer " + token).encode()
        self.jobs = Jobs(database)
        self.handlers = dict(handlers)
        if set(self.handlers) - set(METHODS):
            raise ValueError("Unsupported TesterService operation")

    def uses_token(self, token):
        return hmac.compare_digest(("Bearer " + token).encode(), self._credential)

    def authorize(self, context, key):
        values = [v for k, v in context.invocation_metadata() if k == "authorization"]
        if len(values) != 1 or not hmac.compare_digest(values[0].encode(), self._credential):
            context.abort(grpc.StatusCode.UNAUTHENTICATED, "Tester credential required")
        pair = key.project_id, key.job_id
        try:
            if any(str(UUID(v)) != v for v in pair):
                raise ValueError()
        except ValueError:
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, "Invalid project or job ID")
        return pair

    def Cancel(self, request, context):
        key = self.authorize(context, request)
        try:
            return pb.Cancellation(key=request, accepted=self.jobs.cancel(key))
        except sqlite3.Error:
            context.abort(grpc.StatusCode.UNAVAILABLE, "Job store unavailable")

    def execute(self, method, request, context):
        key = self.authorize(context, request.key)
        if request.ByteSize() > LIMIT:
            context.abort(grpc.StatusCode.RESOURCE_EXHAUSTED, "Task exceeds 4 MiB")
        if digest(request.input_json) != request.input_sha256:
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, "Invalid input digest")
        try:
            data = decode(request.input_json, method + "Input")
        except (ValueError, RecursionError, OverflowError):
            context.abort(grpc.StatusCode.INVALID_ARGUMENT, "Invalid " + method + "Input")

        def active():
            if time.time_ns() // 1_000_000 >= request.deadline_unix_ms:
                raise Rejection(grpc.StatusCode.DEADLINE_EXCEEDED, "Task deadline expired")
            if not context.is_active() or self.jobs.cancelled(key):
                raise Rejection(grpc.StatusCode.CANCELLED, "Cancelled job")

        try:
            active()
            handler = self.handlers.get(method)
            if handler is None:
                raise Rejection(grpc.StatusCode.UNIMPLEMENTED, "No handler configured")
            cached = self.jobs.begin(key, method, request.input_sha256)
            if cached is not None:
                return cached
            try:
                active()
                task = LocalTask(*key, request.deadline_unix_ms, active)
                raw = dumps(handler(data, task)).encode()
                result = pb.Result(key=request.key, input_sha256=request.input_sha256,
                                   output_json=raw, output_sha256=digest(raw), spent_minor=0)
                if result.ByteSize() > LIMIT:
                    raise Rejection(grpc.StatusCode.RESOURCE_EXHAUSTED, "Result exceeds 4 MiB")
                decode(raw, method + "Output")
                active()
                self.jobs.finish(key, result)
                return result
            except Exception:
                self.jobs.release(key)
                raise
        except Rejection as error:
            context.abort(error.code, error.reason)
        except sqlite3.Error:
            context.abort(grpc.StatusCode.UNAVAILABLE, "Job store unavailable")
        except Exception:
            context.abort(grpc.StatusCode.INTERNAL, "Invalid handler result or processing failure")

    def AnalyzeBrief(self, request, context):
        return self.execute("AnalyzeBrief", request, context)

    def ProposeProbes(self, request, context):
        return self.execute("ProposeProbes", request, context)

    def RefineProfile(self, request, context):
        return self.execute("RefineProfile", request, context)

    def GeneratePlan(self, request, context):
        return self.execute("GeneratePlan", request, context)

    def ValidatePlan(self, request, context):
        return self.execute("ValidatePlan", request, context)

    def ExplainFindings(self, request, context):
        return self.execute("ExplainFindings", request, context)
