"""Verified registered Runner/Environment bytes -> existing SessionMaterials.

Derived JSON is registered as new diagnostics; source bytes/IDs are never reused.
"""
from .evaluation_wire import ArtifactRef, ContractError, timestamp, validate_document
from .grpc_server import platform_scenario
from .models import Artifact, Event, Scenario, SessionMaterials, Snapshot, dumps, loads
from uuid import NAMESPACE_URL, uuid5


def ndjson(raw, limit=64 * 1024):
    if raw and not raw.endswith(b"\n"):
        raise ContractError("Truncated NDJSON")
    result = []
    for line, value in enumerate(raw.splitlines(), 1):
        if not value or len(value) > limit:
            raise ContractError("Empty or oversized NDJSON record")
        parsed = loads(value)
        if not isinstance(parsed, dict):
            raise ContractError("NDJSON record must be an object")
        result.append((line, parsed))
    return result


async def collect_materials(job, plan, fetch, register):
    """fetch(ref) checks registry/bytes; register(name, bytes) durably reuses grants."""
    scope = job.scope.model_dump()
    source_ref = job.payload.manifest_ref
    manifest = loads(await fetch(source_ref))
    validate_document("execution-manifest", manifest)
    if any(manifest.get(k) != v for k, v in scope.items()) or manifest["execution_status"] != "executed":
        raise ContractError("Manifest context/status mismatch")
    if manifest["versions"] != plan["versions"] or manifest["seed"] != plan["seed"]:
        raise ContractError("Manifest differs from frozen execution inputs")
    scenario = Scenario.model_validate(platform_scenario(plan["scenario"]))
    specs = {"conversation": "application/x-ndjson", "tool_calls": "application/x-ndjson",
             "environment_snapshot": "application/json", "environment_audit": "application/x-ndjson"}
    refs = {name: ArtifactRef.model_validate(manifest[name + "_ref"]).checked(name, mime) for name, mime in specs.items()}
    if len({ref.artifact_id for ref in [source_ref, *refs.values()]}) != 5:
        raise ContractError("Source artifact identity reused")
    raw = {name: await fetch(ref) for name, ref in refs.items()}
    state = Snapshot.model_validate(loads(raw["environment_snapshot"]))
    crm_id = state.session_id
    audit = ndjson(raw["environment_audit"], limit=16 * 1024 * 1024)
    markers = []
    for line, row in audit:
        if row.get("session_id") != crm_id:
            raise ContractError("Audit CRM session mismatch")
        if not isinstance(row.get("id"), str) or not row["id"]:
            raise ContractError("Audit event identity missing")
        timestamp(row["timestamp"])
        if row.get("action") == "FINALIZE_ATTEMPT":
            markers.append((line, row))
    finalization = None
    if markers:
        if len(markers) != 1 or markers[0] != audit[-1]:
            raise ContractError("Finalization marker must occur exactly once at the end")
        marker = markers[0][1]
        finalization = marker.get("after_state")
        validate_document("finalization", finalization)
        if (marker.get("entity_type") != "session" or marker.get("entity_id") != crm_id
                or finalization["context"] != scope or finalization["environment_session_id"] != crm_id
                or finalization["snapshot_sha256"] != refs["environment_snapshot"].sha256):
            raise ContractError("Finalization scope or snapshot hash mismatch")

    by_id, by_seq, provenance = {}, {}, []
    for name in ("conversation", "tool_calls"):
        previous = 0
        for line, row in ndjson(raw[name]):
            event = Event.model_validate(row)
            if any(getattr(event, k) != v for k, v in scope.items()):
                raise ContractError("Journal context mismatch")
            if name == "tool_calls" and not event.event_kind.startswith("tool."):
                raise ContractError("Non-tool event in tool journal")
            if name == "conversation" and event.event_kind.startswith("tool."):
                raise ContractError("Tool event in conversation journal")
            timestamp(event.occurred_at)
            canonical = dumps(row)
            if event.producer_event_id in by_id and by_id[event.producer_event_id] != canonical:
                raise ContractError("Conflicting event redelivery")
            if event.session_seq in by_seq and dumps(by_seq[event.session_seq]) != canonical:
                raise ContractError("Conflicting journal sequence")
            if event.session_seq < previous and event.producer_event_id not in by_id:
                raise ContractError("Source journal order mismatch")
            previous = max(previous, event.session_seq)
            by_id[event.producer_event_id], by_seq[event.session_seq] = canonical, row
            provenance.append({"source_ref": refs[name].model_dump(), "source_line": line, "session_seq": event.session_seq})
    journal = [by_seq[k] for k in sorted(by_seq)]
    transformations = {}
    for i, row in enumerate(journal):
        # Published Go Runner serializes a nil []string as JSON null when an
        # exchange contains tool calls only. Its meaning is no agent utterances.
        if row["event_kind"] == "agent.message" and "messages" in row["payload"] and row["payload"]["messages"] is None:
            journal[i] = {**row, "payload": {**row["payload"], "messages": []}}
            transformations[row["session_seq"]] = ["/payload/messages:null_to_empty_array"]
    ended = [row for row in journal if row["event_kind"] == "session.ended"]
    complete = bool(len(ended) == 1 and ended[0] == journal[-1]
                    and ended[0]["payload"].get("termination_reason") == manifest["termination_reason"])
    validity = "unknown"
    statuses = []
    for row in journal:
        if row["event_kind"] == "simulation.status":
            value = row["payload"]
            if value.get("validity") not in {"valid", "invalid", "unknown"} or not isinstance(value.get("reason"), str):
                raise ContractError("Invalid simulation status")
            statuses.append(value)
            if validity != "invalid":
                validity = value["validity"]
    if not complete and validity != "invalid":
        validity = "unknown"
    indices = {row["session_seq"]: i for i, row in enumerate(journal)}
    for row in provenance:
        row["normalized_pointer"] = "/" + str(indices[row["session_seq"]])
        row["normalizations"] = transformations.get(row["session_seq"], [])
    journal_raw = dumps(journal).encode()
    # Environment uses wall-clock IDs; two different records may share one on
    # Windows. A registered immutable NDJSON ref + line identifies each occurrence.
    # Give ONLY the derived diagnostics its own IDs, preserving source IDs/lines.
    audit_rows, audit_mapping = [], []
    for i, (line, row) in enumerate(audit):
        identity = str(uuid5(NAMESPACE_URL, "poligon-normalized-audit:v1/" + refs["environment_audit"].artifact_id
            + "/" + refs["environment_audit"].sha256 + "/" + str(line)))
        audit_rows.append({**row, "id": identity})
        audit_mapping.append({"source_ref": refs["environment_audit"].model_dump(), "source_line": line,
            "source_event_id": row["id"], "normalized_event_id": identity, "normalized_pointer": "/events/" + str(i)})
    audit_raw = dumps({"session_id": crm_id, "events": audit_rows, "finalization": finalization}).encode()
    journal_ref = await register("journal", journal_raw)
    audit_ref = await register("audit", audit_raw)
    mapping = {"schema_version": 1, "context": scope, "evaluation_id": job.payload.evaluation_id,
        "source_manifest_ref": source_ref.model_dump(), "normalized_journal_ref": journal_ref.model_dump(),
        "normalized_audit_ref": audit_ref.model_dump(), "journal": provenance,
        "audit": audit_mapping, "audit_identity_policy": "registered_source_ref_sha256_and_one_based_line_v1",
        "simulation_statuses": statuses, "journal_complete": complete, "finalization": finalization}
    await register("provenance", dumps(mapping).encode())
    def artifact(ref, content):
        return Artifact(artifact_id=ref.artifact_id, sha256=ref.sha256, content=content.decode("utf-8"))
    started, finished = (timestamp(manifest["timestamps"][key]) for key in ("started_at", "finished_at"))
    if finished < started:
        raise ContractError("Manifest timestamps are reversed")
    usage = manifest["usage"]
    cost = usage.get("reported_cost_minor") if usage.get("cost_status") == "reported" else None
    return SessionMaterials(context=job.scope, evaluation_id=job.payload.evaluation_id,
        evaluator_version_id=job.payload.evaluator_version_id, manifest_sha256=source_ref.sha256,
        scenario=scenario, environment_session_id=crm_id,
        snapshot=artifact(refs["environment_snapshot"], raw["environment_snapshot"]),
        journal=artifact(journal_ref, journal_raw), audit=artifact(audit_ref, audit_raw),
        snapshot_finalized=bool(finalization), audit_complete=bool(finalization), journal_complete=complete,
        simulation_validity=validity, duration_ms=(finished-started).total_seconds()*1000, cost_minor=cost)
