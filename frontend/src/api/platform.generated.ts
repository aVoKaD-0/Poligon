// Types and routes from Platform e925ff0bffd38e923fa540f6e8f5222b775cc4fb.
// The generated fetch transport is replaced by the application transport.
export type AgentDefinition = { "schema_version": 1; "adapter": "http-json-v1" | "ws-pcm-v1"; "endpoint": string; "credential_ref"?: string; "request_timeout_ms"?: number; "config"?: Record<string, unknown> };
export type ScenarioDefinition = { "schema_version": 1; "dataset_item_id": string; "title": string; "modality": "text" | "voice"; "environment_version_id": string; "template_id": string; "template_version": string; "initial_fixture": Record<string, unknown>; "actor_customer_ref": string; "virtual_clock": string; "business_timezone": string; "client_goal": string; "client_known_facts": Record<string, unknown>; "simulator_version_id": string; "fault_rules": Array<Record<string, unknown>>; "assertions": Array<Record<string, unknown>>; "limits": { "max_client_turns": number; "max_tool_calls": number; "session_duration_ms": number; "budget_minor"?: number }; "seed_policy": Record<string, unknown>; "voice_actions"?: Array<Record<string, unknown>> };
export type ArtifactRef = { "artifact_id": string; "sha256": string; "size_bytes": string; "mime": string; "kind": "conversation" | "tool_calls" | "environment_snapshot" | "environment_audit" | "execution_manifest" | "audio_track" | "audio_alignment" | "assessment" | "diagnostics" };
export type APIError = { "error": { "code": string; "message": string; "request_id": string; "details": Record<string, unknown> } };
export type Project = { "id": string; "name": string; "revision": string; "concurrency": number; "created_at": string };
export type ProjectInput = { "name": string };
export type Member = { "id": string; "user_id": string; "role": "owner" | "editor" | "viewer"; "name": string };
export type MemberInput = { "user_id": string; "role": "owner" | "editor" | "viewer" };
export type RoleInput = { "role": "owner" | "editor" | "viewer" };
export type Resource = { "id": string; "project_id": string; "kind": "agent" | "scenario"; "title": string; "archived": boolean; "revision": string; "dataset_item_id": string | null; "created_at": string };
export type ResourceInput = { "title": string };
export type ResourcePatch = { "title"?: string; "archived"?: boolean };
export type Version = { "id": string; "project_id": string | null; "parent_id": string | null; "kind": "agent" | "scenario" | "environment" | "evaluator" | "simulator"; "version_number": number; "status": "draft" | "published"; "revision": string; "definition": Record<string, unknown>; "definition_sha256": string | null; "created_at": string; "published_at": string | null };
export type AgentVersionInput = { "definition": Record<string, unknown> };
export type ScenarioVersionInput = { "definition": Record<string, unknown> };
export type Credential = { "id": string; "project_id": string; "label": string; "created_at"?: string; "revoked_at"?: string | null };
export type CredentialInput = { "label": string; "value": string };
export type RunInput = { "agent_version_id": string; "scenario_version_ids": Array<string>; "evaluator_version_id": string; "repeats": number; "seed": number; "concurrency": number };
export type Run = { "id": string; "project_id": string; "status": "queued" | "running" | "cancelling" | "completed" | "cancelled" | "failed"; "verdict": "pass" | "fail" | "inconclusive" | null; "agent_version_id": string; "evaluator_version_id": string; "scenario_version_ids": Array<string>; "session_count": number; "seed": number; "repeats": number; "counts_by_status": Record<string, number>; "counts_by_verdict": Record<string, number>; "revision": string; "last_event_cursor": string; "cancel_requested": boolean; "concurrency": number; "queue_timeout_ms": number; "created_at": string; "started_at": string | null; "finished_at": string | null };
export type RunAccepted = { "run_id": string; "status": string; "session_count": number; "created_at": string };
export type Session = { "id": string; "project_id": string; "run_id": string; "scenario_version_id": string; "dataset_item_id": string; "repetition_index": number; "seed": number; "revision"?: string; "status": "queued" | "running" | "evaluating" | "completed" | "cancelled" | "failed"; "verdict": "pass" | "fail" | "inconclusive" | null; "current_attempt_no": number; "current_evaluation_id": string | null; "primary_evaluation_id": string | null; "error": Record<string, unknown> | null; "completeness": Record<string, unknown>; "attempts"?: Array<Record<string, unknown>> };
export type Evaluation = { "id": string; "session_id": string; "attempt_no": number; "evaluation_group_id": string; "purpose": "primary" | "manual"; "retry_index": number; "current": boolean; "evaluator_version_id": string; "status": "queued" | "running" | "completed" | "failed" | "cancelled"; "cancel_requested": boolean; "lease_expiry": string | null; "deadline": string | null; "assessment_ref": ArtifactRef | null; "assessment": Record<string, unknown> | null; "error": Record<string, unknown> | null; "created_at": string };
export type EvaluationInput = { "evaluator_version_id": string };
export type EvaluationAccepted = { "evaluation_id": string; "evaluation_group_id": string; "purpose": "manual"; "status": "queued" };
export type Profile = { "id": string; "name": string; "csrf_token": string; "session_expires_at": string; "project_roles": Array<{ "project_id": string; "role": "owner" | "editor" | "viewer" }> };
export type Report = { "run": Run; "sessions": Array<Record<string, unknown>>; "assertion_counts": Record<string, number>; "pass_rate": { "passed": number; "denominator": number; "excluded": number; "inconclusive": number }; "usage": Record<string, unknown>; "artifact_refs": Array<Record<string, unknown>> };
export type Comparison = { "baseline_run_id": string; "candidate_run_id": string; "items": Array<{ "case": string; "baseline": Record<string, unknown> | null; "candidate": Record<string, unknown> | null; "change": "unchanged" | "missing" | "excluded" | "improved" | "regressed" }> };
export type SessionEventsPage = { "items": Array<Record<string, unknown>>; "next_cursor": string | null; "attempt_no": number; "completeness": Record<string, unknown> };
export type ProjectPage = { "items": Array<Project>; "next_cursor": string | null };
export type MemberPage = { "items": Array<Member>; "next_cursor": string | null };
export type ResourcePage = { "items": Array<Resource>; "next_cursor": string | null };
export type VersionPage = { "items": Array<Version>; "next_cursor": string | null };
export type CredentialPage = { "items": Array<Credential>; "next_cursor": string | null };
export type RunPage = { "items": Array<Run>; "next_cursor": string | null };
export type SessionPage = { "items": Array<Session>; "next_cursor": string | null };
export type EvaluationPage = { "items": Array<Evaluation>; "next_cursor": string | null };
export type PasswordLoginInput = { "username": string; "password": string };
export type PasswordRegisterInput = { "username": string; "password": string; "name"?: string };
export type PasswordSession = { "id": string; "name": string };
export type Operations = {
  loginWithPassword: { request: PasswordLoginInput; response: PasswordSession; path: Record<string, unknown> };
  registerWithPassword: { request: PasswordRegisterInput; response: PasswordSession; path: Record<string, unknown> };
  logout: { request: unknown; response: Record<string, unknown>; path: Record<string, unknown> };
  getProfile: { request: unknown; response: Profile; path: Record<string, unknown> };
  listProjects: { request: unknown; response: ProjectPage; path: Record<string, unknown> };
  createProject: { request: ProjectInput; response: Project; path: Record<string, unknown> };
  getProject: { request: unknown; response: Project; path: { "project_id": string } };
  updateProject: { request: ProjectInput; response: Project; path: { "project_id": string } };
  listMembers: { request: unknown; response: MemberPage; path: { "project_id": string } };
  addMember: { request: MemberInput; response: Record<string, unknown>; path: { "project_id": string } };
  updateMember: { request: RoleInput; response: Record<string, unknown>; path: { "project_id": string; "user_id": string } };
  deleteMember: { request: unknown; response: Record<string, unknown>; path: { "project_id": string; "user_id": string } };
  listAgents: { request: unknown; response: ResourcePage; path: { "project_id": string } };
  createAgent: { request: ResourceInput; response: Resource; path: { "project_id": string } };
  getAgent: { request: unknown; response: Resource; path: { "project_id": string; "resource_id": string } };
  updateAgent: { request: ResourcePatch; response: Resource; path: { "project_id": string; "resource_id": string } };
  listAgentVersions: { request: unknown; response: VersionPage; path: { "project_id": string; "resource_id": string } };
  createAgentVersion: { request: AgentVersionInput; response: Version; path: { "project_id": string; "resource_id": string } };
  getAgentVersion: { request: unknown; response: Version; path: { "project_id": string; "resource_id": string; "version_id": string } };
  updateAgentVersion: { request: AgentVersionInput; response: Version; path: { "project_id": string; "resource_id": string; "version_id": string } };
  publishAgentVersion: { request: unknown; response: Version; path: { "project_id": string; "resource_id": string; "version_id": string } };
  listScenarios: { request: unknown; response: ResourcePage; path: { "project_id": string } };
  createScenario: { request: ResourceInput; response: Resource; path: { "project_id": string } };
  getScenario: { request: unknown; response: Resource; path: { "project_id": string; "resource_id": string } };
  updateScenario: { request: ResourcePatch; response: Resource; path: { "project_id": string; "resource_id": string } };
  listScenarioVersions: { request: unknown; response: VersionPage; path: { "project_id": string; "resource_id": string } };
  createScenarioVersion: { request: ScenarioVersionInput; response: Version; path: { "project_id": string; "resource_id": string } };
  getScenarioVersion: { request: unknown; response: Version; path: { "project_id": string; "resource_id": string; "version_id": string } };
  updateScenarioVersion: { request: ScenarioVersionInput; response: Version; path: { "project_id": string; "resource_id": string; "version_id": string } };
  publishScenarioVersion: { request: unknown; response: Version; path: { "project_id": string; "resource_id": string; "version_id": string } };
  listEnvironmentVersions: { request: unknown; response: VersionPage; path: { "project_id": string } };
  getEnvironmentVersion: { request: unknown; response: Version; path: { "project_id": string; "version_id": string } };
  listEvaluatorVersions: { request: unknown; response: VersionPage; path: { "project_id": string } };
  getEvaluatorVersion: { request: unknown; response: Version; path: { "project_id": string; "version_id": string } };
  listSimulatorVersions: { request: unknown; response: VersionPage; path: { "project_id": string } };
  getSimulatorVersion: { request: unknown; response: Version; path: { "project_id": string; "version_id": string } };
  listCredentials: { request: unknown; response: CredentialPage; path: { "project_id": string } };
  createCredential: { request: CredentialInput; response: Credential; path: { "project_id": string } };
  revokeCredential: { request: unknown; response: Record<string, unknown>; path: { "project_id": string; "credential_id": string } };
  listRuns: { request: unknown; response: RunPage; path: { "project_id": string } };
  createRun: { request: RunInput; response: RunAccepted; path: { "project_id": string } };
  getRun: { request: unknown; response: Run; path: { "project_id": string; "run_id": string } };
  cancelRun: { request: unknown; response: Run; path: { "project_id": string; "run_id": string } };
  retryRun: { request: Record<string, unknown>; response: RunAccepted; path: { "project_id": string; "run_id": string } };
  listSessions: { request: unknown; response: SessionPage; path: { "project_id": string; "run_id": string } };
  getReport: { request: unknown; response: Report; path: { "project_id": string; "run_id": string } };
  getSession: { request: unknown; response: Session; path: { "project_id": string; "session_id": string } };
  getSessionEvents: { request: unknown; response: SessionEventsPage; path: { "project_id": string; "session_id": string } };
  getAssessment: { request: unknown; response: Record<string, unknown>; path: { "project_id": string; "session_id": string } };
  reevaluate: { request: EvaluationInput; response: EvaluationAccepted; path: { "project_id": string; "session_id": string } };
  listEvaluations: { request: unknown; response: EvaluationPage; path: { "project_id": string; "session_id": string } };
  getEvaluation: { request: unknown; response: Evaluation; path: { "project_id": string; "session_id": string; "evaluation_id": string } };
  cancelEvaluation: { request: unknown; response: Record<string, unknown>; path: { "project_id": string; "session_id": string; "evaluation_id": string } };
  compareRuns: { request: unknown; response: Comparison; path: { "project_id": string } };
};
export const routes = {
  "loginWithPassword": {
    "method": "POST",
    "path": "/api/v1/auth/login"
  },
  "registerWithPassword": {
    "method": "POST",
    "path": "/api/v1/auth/register"
  },
  "logout": {
    "method": "POST",
    "path": "/api/v1/auth/logout"
  },
  "getProfile": {
    "method": "GET",
    "path": "/api/v1/me"
  },
  "listProjects": {
    "method": "GET",
    "path": "/api/v1/projects"
  },
  "createProject": {
    "method": "POST",
    "path": "/api/v1/projects"
  },
  "getProject": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}"
  },
  "updateProject": {
    "method": "PATCH",
    "path": "/api/v1/projects/{project_id}"
  },
  "listMembers": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/members"
  },
  "addMember": {
    "method": "POST",
    "path": "/api/v1/projects/{project_id}/members"
  },
  "updateMember": {
    "method": "PATCH",
    "path": "/api/v1/projects/{project_id}/members/{user_id}"
  },
  "deleteMember": {
    "method": "DELETE",
    "path": "/api/v1/projects/{project_id}/members/{user_id}"
  },
  "listAgents": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/agents"
  },
  "createAgent": {
    "method": "POST",
    "path": "/api/v1/projects/{project_id}/agents"
  },
  "getAgent": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/agents/{resource_id}"
  },
  "updateAgent": {
    "method": "PATCH",
    "path": "/api/v1/projects/{project_id}/agents/{resource_id}"
  },
  "listAgentVersions": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/agents/{resource_id}/versions"
  },
  "createAgentVersion": {
    "method": "POST",
    "path": "/api/v1/projects/{project_id}/agents/{resource_id}/versions"
  },
  "getAgentVersion": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/agents/{resource_id}/versions/{version_id}"
  },
  "updateAgentVersion": {
    "method": "PATCH",
    "path": "/api/v1/projects/{project_id}/agents/{resource_id}/versions/{version_id}"
  },
  "publishAgentVersion": {
    "method": "POST",
    "path": "/api/v1/projects/{project_id}/agents/{resource_id}/versions/{version_id}/publish"
  },
  "listScenarios": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/scenarios"
  },
  "createScenario": {
    "method": "POST",
    "path": "/api/v1/projects/{project_id}/scenarios"
  },
  "getScenario": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/scenarios/{resource_id}"
  },
  "updateScenario": {
    "method": "PATCH",
    "path": "/api/v1/projects/{project_id}/scenarios/{resource_id}"
  },
  "listScenarioVersions": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/scenarios/{resource_id}/versions"
  },
  "createScenarioVersion": {
    "method": "POST",
    "path": "/api/v1/projects/{project_id}/scenarios/{resource_id}/versions"
  },
  "getScenarioVersion": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/scenarios/{resource_id}/versions/{version_id}"
  },
  "updateScenarioVersion": {
    "method": "PATCH",
    "path": "/api/v1/projects/{project_id}/scenarios/{resource_id}/versions/{version_id}"
  },
  "publishScenarioVersion": {
    "method": "POST",
    "path": "/api/v1/projects/{project_id}/scenarios/{resource_id}/versions/{version_id}/publish"
  },
  "listEnvironmentVersions": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/environment-versions"
  },
  "getEnvironmentVersion": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/environment-versions/{version_id}"
  },
  "listEvaluatorVersions": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/evaluator-versions"
  },
  "getEvaluatorVersion": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/evaluator-versions/{version_id}"
  },
  "listSimulatorVersions": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/simulator-versions"
  },
  "getSimulatorVersion": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/simulator-versions/{version_id}"
  },
  "listCredentials": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/credentials"
  },
  "createCredential": {
    "method": "POST",
    "path": "/api/v1/projects/{project_id}/credentials"
  },
  "revokeCredential": {
    "method": "DELETE",
    "path": "/api/v1/projects/{project_id}/credentials/{credential_id}"
  },
  "listRuns": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/runs"
  },
  "createRun": {
    "method": "POST",
    "path": "/api/v1/projects/{project_id}/runs"
  },
  "getRun": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/runs/{run_id}"
  },
  "cancelRun": {
    "method": "POST",
    "path": "/api/v1/projects/{project_id}/runs/{run_id}/cancel"
  },
  "retryRun": {
    "method": "POST",
    "path": "/api/v1/projects/{project_id}/runs/{run_id}/retry"
  },
  "listSessions": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/runs/{run_id}/sessions"
  },
  "getReport": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/runs/{run_id}/report"
  },
  "getSession": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/sessions/{session_id}"
  },
  "getSessionEvents": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/sessions/{session_id}/events"
  },
  "getAssessment": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/sessions/{session_id}/assessment"
  },
  "reevaluate": {
    "method": "POST",
    "path": "/api/v1/projects/{project_id}/sessions/{session_id}/reevaluate"
  },
  "listEvaluations": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/sessions/{session_id}/evaluations"
  },
  "getEvaluation": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/sessions/{session_id}/evaluations/{evaluation_id}"
  },
  "cancelEvaluation": {
    "method": "POST",
    "path": "/api/v1/projects/{project_id}/sessions/{session_id}/evaluations/{evaluation_id}/cancel"
  },
  "compareRuns": {
    "method": "GET",
    "path": "/api/v1/projects/{project_id}/comparisons"
  }
} as const;
