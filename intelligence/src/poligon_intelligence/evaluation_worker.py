"""Durable NATS evaluation worker around the existing deterministic evaluator."""
import asyncio
from contextlib import suppress
from datetime import datetime, timezone
import os
from pathlib import Path
import sqlite3
import time
from uuid import uuid4

import grpc
import nats
from nats.js.api import AckPolicy, ConsumerConfig

from .capabilities import definition, definition_hash
from .evaluation import evaluate
from .evaluation_wire import ContractError, EvaluationJob, canonical_hash, sha, timestamp, validate_document
from .material_adapter import collect_materials
from .models import Scope, dumps, loads
from .platform_catalog import load_catalog
from .worker_transport import Cancellation, ControlClient, DependencyError, LeaseLost, WorkerConfig

SUBJECT = "poligon.cmd.evaluation.execute.v1"


class DurableState:
    """One process per database; transactions precede external side effects."""
    def __init__(self, path):
        path = Path(path).resolve()
        path.parent.mkdir(parents=True, exist_ok=True)
        self.lock = path.with_suffix(path.suffix + ".lock").open("a+b")
        self.lock.seek(0, 2)
        if self.lock.tell() == 0:
            self.lock.write(b"0"); self.lock.flush()
        self.lock.seek(0)
        try:
            if os.name == "nt":
                import msvcrt
                msvcrt.locking(self.lock.fileno(), msvcrt.LK_NBLCK, 1)
            else:
                import fcntl
                fcntl.flock(self.lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except OSError:
            self.lock.close()
            raise ValueError("An evaluation worker already owns this database") from None
        self.db = sqlite3.connect(path)
        self.db.execute("PRAGMA journal_mode=WAL")
        self.db.execute("PRAGMA synchronous=FULL")
        self.db.executescript("""CREATE TABLE IF NOT EXISTS meta(key TEXT PRIMARY KEY,value TEXT NOT NULL);
            CREATE TABLE IF NOT EXISTS jobs(key TEXT PRIMARY KEY,intent TEXT NOT NULL,data TEXT NOT NULL);
            CREATE TABLE IF NOT EXISTS messages(id TEXT PRIMARY KEY,hash TEXT NOT NULL,job TEXT NOT NULL);""")
        self.db.execute("INSERT OR IGNORE INTO meta VALUES('worker_id',?)", (str(uuid4()),))
        self.db.commit()
        self.worker_id = self.db.execute("SELECT value FROM meta WHERE key='worker_id'").fetchone()[0]
        self.key, self.data = None, None

    def open(self, job, raw):
        intent = dumps({"context": job.scope.model_dump(), "payload": job.payload.model_dump()})
        with self.db:
            for identity in {job.message_id, job.producer_event_id}:
                old = self.db.execute("SELECT hash,job FROM messages WHERE id=?", (identity,)).fetchone()
                if old and old != (sha(raw), job.key):
                    raise ContractError("Command identity reused with conflicting bytes")
                self.db.execute("INSERT OR IGNORE INTO messages VALUES(?,?,?)", (identity, sha(raw), job.key))
            old = self.db.execute("SELECT intent,data FROM jobs WHERE key=?", (job.key,)).fetchone()
            if old and old[0] != intent:
                raise ContractError("Evaluation identity reused with different scope or inputs")
            self.key, self.data = job.key, loads(old[1]) if old else {}
            if not old:
                self.db.execute("INSERT INTO jobs VALUES(?,?,?)", (job.key, intent, dumps(self.data)))
        return self

    def save(self):
        with self.db:
            self.db.execute("UPDATE jobs SET data=? WHERE key=?", (dumps(self.data), self.key))

    def close(self):
        self.db.close()
        self.lock.close()


class Guard:
    def __init__(self, control, job, response):
        self.control, self.job, self.lease = control, job, response.lease_id
        self.lost, self.cancelled = False, response.cancel_requested
        self.update(response)

    def update(self, response):
        if not response.accepted or response.lease_id != self.lease:
            self.lost = True
            raise LeaseLost()
        remaining = (timestamp(response.lease_expires_at)-datetime.now(timezone.utc)).total_seconds()
        # Reserve time for transport/scheduling rather than trusting a nearly expired lease.
        self.until = time.monotonic() + remaining - 0.5
        self.cancelled = response.cancel_requested
        self.check(allow_cancel=True)

    def check(self, allow_cancel=False):
        if self.lost or time.monotonic() >= self.until:
            raise LeaseLost()
        if self.cancelled and not allow_cancel:
            raise Cancellation()

    async def pulse(self):
        self.check(allow_cancel=True)
        try:
            response = await self.control.call("HeartbeatEvaluation", self.control.lease_request(self.job, self.lease))
            self.update(response)
        except Exception:
            self.lost = True
            raise

    async def heartbeat(self, msg):
        try:
            while True:
                await asyncio.sleep(10)
                await self.pulse()
                await msg.in_progress()
        except asyncio.CancelledError:
            raise
        except Exception:
            self.lost = True


def frozen_plan(job, response):
    plan = loads(response.runtime_plan_json)
    if not isinstance(plan, dict) or canonical_hash(plan) != response.runtime_plan_sha256:
        raise ContractError("Frozen plan JCS hash mismatch")
    if Scope.model_validate(plan["context"]) != job.scope or plan.get("schema_version") != 1:
        raise ContractError("Frozen plan scope mismatch")
    shared = load_catalog()
    for kind in ("agent", "scenario", "environment", "simulator", "evaluator"):
        if canonical_hash(plan[kind]) != plan["version_hashes"][kind]:
            raise ContractError("Frozen definition hash mismatch")
    for kind in ("environment", "simulator"):
        row = shared.version(kind)
        if plan[kind] != row["definition"] or plan["versions"][kind + "_version_id"] != row["id"]:
            raise ContractError("Frozen provider differs from published supported catalog")
    assigned = loads(response.evaluation_definition_json)
    if (response.evaluation_version_id != job.payload.evaluator_version_id or assigned != definition("evaluator")
            or canonical_hash(assigned) != response.evaluation_definition_sha256
            or response.evaluation_definition_sha256 != definition_hash("evaluator")):
        raise ContractError("Assigned evaluator version/definition/hash unsupported")
    # Manual evaluation uses this assignment; original execution evaluator stays frozen.
    return plan


class EvaluationWorker:
    def __init__(self, control, state, jetstream):
        self.control, self.state, self.js = control, state, jetstream

    async def publish_terminal(self, job, guard, msg):
        while True:
            guard.check(allow_cancel=True)
            terminal = self.state.data["terminal"]
            if guard.cancelled and terminal["kind"] != "cancelled":
                self.terminal(job, "cancelled", {})
                terminal = self.state.data["terminal"]
            guard.check(allow_cancel=terminal["kind"] == "cancelled")
            try:
                await self.js.publish("poligon.evt.evaluation." + terminal["kind"] + ".v1",
                    terminal["raw"].encode(), headers={"Nats-Msg-Id": terminal["id"]}, timeout=2)
                # PubAck means durable broker storage, not that Platform has applied it.
                await msg.ack_sync(timeout=2)
                return
            except (nats.errors.Error, asyncio.TimeoutError, OSError):
                await asyncio.sleep(0.25)

    def terminal(self, job, kind, payload):
        old = self.state.data.get("terminal")
        if old and old["kind"] == kind:
            return
        if old:
            if kind != "cancelled":
                raise ContractError("Cannot replace a durably prepared terminal result")
            self.state.data.setdefault("superseded", []).append(old)
        identity = str(uuid4())
        self.state.data["terminal"] = {"kind": kind, "id": identity, "raw": job.terminal(kind, identity, payload).decode()}
        self.state.save()

    async def process(self, msg):
        try:
            job = EvaluationJob.parse(msg.data)
            self.state.open(job, msg.data)
        except (ValueError, KeyError, TypeError):
            print("evaluation command rejected: invalid identity or contract", flush=True)
            await msg.term()
            return
        try:
            claim = await self.control.call("ClaimEvaluation", self.control.lease_request(job))
        except grpc.RpcError:
            await msg.nak(delay=2)
            return
        if not claim.accepted:
            if claim.reason in {"CAPACITY_EXCEEDED", "ALREADY_CLAIMED"}:
                await msg.nak(delay=2)
            else:
                # Current job/attempt ownership and cancellation remain Platform's decision.
                await msg.ack_sync(timeout=2)
            return
        guard = Guard(self.control, job, claim)
        heartbeat = asyncio.create_task(guard.heartbeat(msg))
        try:
            try:
                guard.check()
                plan = frozen_plan(job, claim)
                fingerprint = {"plan_sha256": claim.runtime_plan_sha256, "plan_ref": claim.runtime_plan_ref,
                    "evaluation_version_id": claim.evaluation_version_id,
                    "evaluation_definition_sha256": claim.evaluation_definition_sha256}
                previous = self.state.data.setdefault("frozen", fingerprint)
                if previous != fingerprint:
                    raise ContractError("Retry changed frozen plan or evaluation assignment")
                self.state.save()
                if "terminal" not in self.state.data:
                    async def fetch(ref):
                        return await self.control.fetch(job, guard, ref)
                    async def register(name, raw):
                        return await self.control.register(job, guard, self.state, name, raw)
                    materials = await collect_materials(job, plan, fetch, register)
                    guard.check()
                    assessment = await asyncio.to_thread(evaluate, materials)
                    guard.check()
                    value = assessment.model_dump()
                    validate_document("assessment", value)
                    # Check all JSON evidence pointers against the actual registered content.
                    contents = {a.artifact_id: loads(a.content) for a in (materials.snapshot, materials.journal, materials.audit) if a}
                    for assertion in assessment.assertions:
                        for evidence in assertion.evidence:
                            target = contents[evidence.artifact_id]
                            for segment in evidence.json_pointer.split("/")[1:]:
                                segment = segment.replace("~1", "/").replace("~0", "~")
                                target = target[int(segment)] if isinstance(target, list) else target[segment]
                    ref = await self.control.register(job, guard, self.state, "assessment", dumps(value).encode(), "assessment")
                    self.terminal(job, "completed", {"assessment_ref": ref.model_dump(),
                        "assessment_sha256": ref.sha256, "verdict": assessment.verdict})
            except Cancellation:
                guard.check(allow_cancel=True)
                self.terminal(job, "cancelled", {})
            except (ContractError, ValueError, KeyError, TypeError) as error:
                guard.check()
                # ContractError messages are fixed application text, never raw payloads.
                reason = str(error) if isinstance(error, ContractError) else type(error).__name__
                print("evaluation material rejected: " + reason, flush=True)
                self.state.data["contract_error"] = reason
                self.state.save()
                self.terminal(job, "failed", {"error_code": "INTEGRATION_CONTRACT_ERROR", "retryable": False})
            except (grpc.RpcError, DependencyError, OSError):
                guard.check()
                self.terminal(job, "failed", {"error_code": "DEPENDENCY_UNAVAILABLE", "retryable": True})
            await guard.pulse()  # Confirm current ownership/cancellation immediately before publication.
            await self.publish_terminal(job, guard, msg)
            print("evaluation terminal stored in broker: " + self.state.data["terminal"]["kind"], flush=True)
        except Cancellation:
            try:
                guard.check(allow_cancel=True)
                self.terminal(job, "cancelled", {})
                await self.publish_terminal(job, guard, msg)
            except LeaseLost:
                await msg.nak(delay=2)
        except LeaseLost:
            await msg.nak(delay=2)
        finally:
            heartbeat.cancel()
            with suppress(asyncio.CancelledError):
                await heartbeat


async def run_worker(config=None):
    config = config or WorkerConfig.from_environment()
    state = DurableState(config.database)
    control = ControlClient(config, state.worker_id)
    broker = None
    try:
        # The published ACL owns streams; workers create/bind only their consumer.
        broker = await nats.connect(config.nats_url, user="intelligence", password=config.nats_password,
            connect_timeout=3, max_reconnect_attempts=3, name="poligon-intelligence-evaluation")
        js = broker.jetstream()
        subscription = await js.pull_subscribe(SUBJECT, durable=config.durable, stream="POLIGON_EVALUATION",
            config=ConsumerConfig(durable_name=config.durable, filter_subject=SUBJECT, ack_policy=AckPolicy.EXPLICIT,
                ack_wait=30, max_ack_pending=1))
        print("evaluation worker ready: local integration profile", flush=True)
        worker = EvaluationWorker(control, state, js)
        while True:
            try:
                messages = await subscription.fetch(batch=1, timeout=1)
            except nats.errors.TimeoutError:
                continue
            try:
                await worker.process(messages[0])
            except Exception as error:
                # Preserve unacked job/state for recovery. Never print hostile source bytes or URLs.
                print("evaluation interrupted: " + type(error).__name__, flush=True)
                with suppress(Exception):
                    await messages[0].nak(delay=2)
    finally:
        if broker is not None:
            await broker.close()
        await control.close()
        state.close()


if __name__ == "__main__":
    try:
        asyncio.run(run_worker())
    except KeyboardInterrupt:
        pass
    except Exception as error:
        print("evaluation worker stopped: " + type(error).__name__, flush=True)
        raise SystemExit(1) from None
