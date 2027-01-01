// Generated from platform.target.json · 976f98f95fff4b2526744e8b007f8ba62ef296be73d2d891481263c95f707de4
export type AgentDefinition = { schema_version: 1; adapter: "http-json-v1" | "ws-pcm-v1"; endpoint: string; credential_ref?: string; request_timeout_ms?: number; config?: Record<string, unknown> }
export type ScenarioDefinition = { schema_version: 1; dataset_item_id: string; title: string; modality: "text" | "voice"; environment_version_id: string; template_id: string; template_version: string; initial_fixture: Record<string, unknown>; actor_customer_ref: string; virtual_clock: string; business_timezone: string; client_goal: string; client_known_facts: Record<string, unknown>; simulator_version_id: string; fault_rules: Array<Record<string, unknown>>; assertions: Array<Record<string, unknown>>; limits: { max_client_turns: number; max_tool_calls: number; session_duration_ms: number; budget_minor?: number }; seed_policy: Record<string, unknown>; voice_actions?: Array<Record<string, unknown>> }
export type ArtifactRef = { artifact_id: string; sha256: string; size_bytes: string; mime: string; kind: "conversation" | "tool_calls" | "environment_snapshot" | "environment_audit" | "execution_manifest" | "audio_track" | "audio_alignment" | "assessment" | "diagnostics" }
export type APIError = { error: { code: string; message: string; request_id: string; details: Record<string, unknown> } }
export type Project = { id: string; name: string; revision: string; concurrency: number; created_at: string; description?: string; timezone?: string; archived?: boolean }
export type ProjectInput = { name: string; description?: string; timezone?: string; archived?: boolean }
export type Member = { id: string; user_id: string; role: "owner" | "editor" | "viewer"; name: string }
export type MemberInput = { user_id: string; role: "owner" | "editor" | "viewer" }
export type RoleInput = { role: "owner" | "editor" | "viewer" }
export type Resource = { id: string; project_id: string; kind: "agent" | "scenario"; title: string; archived: boolean; revision: string; dataset_item_id: string | null; created_at: string }
export type ResourceInput = { title: string }
export type ResourcePatch = { title?: string; archived?: boolean }
export type Version = { id: string; project_id: string | null; parent_id: string | null; kind: "agent" | "scenario" | "environment" | "evaluator" | "simulator"; version_number: number; status: "draft" | "published"; revision: string; definition: Record<string, unknown>; definition_sha256: string | null; created_at: string; published_at: string | null }
export type AgentVersionInput = { definition: Record<string, unknown> }
export type ScenarioVersionInput = { definition: Record<string, unknown> }
export type Credential = { id: string; project_id: string; label: string; created_at?: string; revoked_at?: string | null }
export type CredentialInput = { label: string; value: string }
export type RunInput = { agent_version_id: string; scenario_version_ids: Array<string>; evaluator_version_id: string; repeats: number; seed: number; concurrency: number }
export type Run = { id: string; project_id: string; status: "queued" | "running" | "cancelling" | "completed" | "cancelled" | "failed"; verdict: "pass" | "fail" | "inconclusive" | null; agent_version_id: string; evaluator_version_id: string; scenario_version_ids: Array<string>; session_count: number; seed: number; repeats: number; counts_by_status: Record<string, number>; counts_by_verdict: Record<string, number>; revision: string; last_event_cursor: string; cancel_requested: boolean; concurrency: number; queue_timeout_ms: number; created_at: string; started_at: string | null; finished_at: string | null }
export type RunAccepted = { run_id: string; status: string; session_count: number; created_at: string }
export type Session = { id: string; project_id: string; run_id: string; scenario_version_id: string; dataset_item_id: string; repetition_index: number; seed: number; revision?: string; status: "queued" | "running" | "evaluating" | "completed" | "cancelled" | "failed"; verdict: "pass" | "fail" | "inconclusive" | null; current_attempt_no: number; current_evaluation_id: string | null; primary_evaluation_id: string | null; error: Record<string, unknown> | null; completeness: Record<string, unknown>; attempts?: Array<Record<string, unknown>> }
export type Evaluation = { id: string; session_id: string; attempt_no: number; evaluation_group_id: string; purpose: "primary" | "manual"; retry_index: number; current: boolean; evaluator_version_id: string; status: "queued" | "running" | "completed" | "failed" | "cancelled"; cancel_requested: boolean; lease_expiry: string | null; deadline: string | null; assessment_ref: ArtifactRef | null; assessment: Record<string, unknown> | null; error: Record<string, unknown> | null; created_at: string }
export type EvaluationInput = { evaluator_version_id: string }
export type EvaluationAccepted = { evaluation_id: string; evaluation_group_id: string; purpose: "manual"; status: "queued" }
export type Profile = { id: string; name: string; nickname: string; email: string | null; email_verified: boolean; created_at: string | null; csrf_token: string; session_expires_at: string; project_roles: Array<{ project_id: string; role: "owner" | "editor" | "viewer" }>; phone: string | null; phone_verified: boolean; mfa_enabled: boolean }
export type Report = { run: Run; sessions: Array<Record<string, unknown>>; assertion_counts: Record<string, number>; pass_rate: { passed: number; denominator: number; excluded: number; inconclusive: number }; usage: Record<string, unknown>; artifact_refs: Array<Record<string, unknown>> }
export type Comparison = { baseline_run_id: string; candidate_run_id: string; items: Array<{ case: string; baseline: Record<string, unknown> | null; candidate: Record<string, unknown> | null; change: "unchanged" | "missing" | "excluded" | "improved" | "regressed" }> }
export type SessionEventsPage = { items: Array<Record<string, unknown>>; next_cursor: string | null; attempt_no: number; completeness: Record<string, unknown> }
export type ProjectPage = { items: Array<Project>; next_cursor: string | null }
export type MemberPage = { items: Array<Member>; next_cursor: string | null }
export type ResourcePage = { items: Array<Resource>; next_cursor: string | null }
export type VersionPage = { items: Array<Version>; next_cursor: string | null }
export type CredentialPage = { items: Array<Credential>; next_cursor: string | null }
export type RunPage = { items: Array<Run>; next_cursor: string | null }
export type SessionPage = { items: Array<Session>; next_cursor: string | null }
export type EvaluationPage = { items: Array<Evaluation>; next_cursor: string | null }
export type PasswordLoginInput = { email: string; password: string } | { username: string; password: string } | { phone: string; password: string }
export type PasswordRegisterInput = { email: string; password: string; nickname: string } | { phone: string; nickname: string; password: string }
export type EmailProof = { challenge_id: string; code: string }
export type EmailChallenge = { challenge_id: string; expires_in: number; resend_after: number }
export type PasswordResetRequest = { email: string } | { phone: string }
export type PasswordResetInput = { challenge_id: string; code: string; new_password: string }
export type PasswordChangeInput = { current_password: string; new_password: string }
export type ProfilePatch = { nickname: string }
export type ProfileEmailInput = { email: string; current_password: string }
export type DeleteProfileInput = { current_password: string }
export type PasswordSession = { id: string; name: string }
export type AccountAction = { ok: boolean }
export type ApiFailure = { error: { code: string; message: string; request_id: string; details: Record<string, unknown> } }
export type Receipt = { ok: true }
export type SecondFactor = { challenge_id: string; expires_in: number; methods: Array<"totp" | "recovery"> }
export type SourceFragment = { document_id: string; revision: number; locator: string; text: string }
export type BriefInput = { goal: string; language: string; allowed: Array<string>; forbidden: Array<string>; success: Array<string>; sources: Array<SourceFragment>; agent_version_id?: string; channel?: string; operator_policy?: string; hosting?: "cloud" | "on_prem"; budget_minor?: number; current_problem?: string; volume_per_month?: number; impact_minor?: number; region?: string; timezone?: string; acceptance_owner?: string; external_model_consent?: boolean }
export type BriefRecord = { id: string; revision: number; state: "draft" | "submitted"; content: BriefInput }
export type Budget = { currency: "RUB"; max_cost_minor: number; max_turns: number; max_calls: number; max_sessions: number; deadline_seconds: number }
export type CapabilitySet = { environment_version_id: string; simulator_version_id: string; evaluator_version_id: string; tools: Array<string>; faults: Array<string>; rules: Array<string>; initial_orders: boolean; evidence: Array<string> }
export type Requirement = { key: string; statement: string; source: string; confirmed: boolean; evidence: Array<string>; observations: Array<string>; gap?: string }
export type Question = { key: string; text: string; blocks: Array<string>; reason: string }
export type AgentProfile = { requirements: Array<Requirement>; questions: Array<Question>; limitations: Array<string>; observed_tools?: Array<string> }
export type Answer = { question: string; answer: string }
export type InitialOrder = { id: string; client_id: string; address: string; date: string; time_window: string; status: "active" | "cancelled"; version: number; slot_id?: string }
export type Finding = { case_key: string; requirement: string; expected: string; actual: string; verdict: "pass" | "fail" | "inconclusive"; evidence: Array<{ artifact_id: string; sha256: string; locator: string }>; severity: "critical" | "major" | "minor" | "info"; recommendation: string; hypothesis?: string }
export type PlanCase = { key: string; requirements: Array<string>; risk: string; priority: "critical" | "normal"; goal: string; expected: string; evidence: Array<string>; tools: Array<string>; state: "ready" | "blocked" | "excluded"; reason?: string; definition?: ScenarioDefinition }
export type TestPlan = { cases: Array<PlanCase>; uncovered: Array<string>; estimate_minor?: number; limits: Budget }
export type CheckIssue = { code: string; path: string; message: string }
export type PlanReview = { issues: Array<CheckIssue>; ready: Array<string>; uncovered: Array<string>; valid: boolean; plan: RevisionRef }
export type ResultSummary = { findings: Array<Finding>; limitations: Array<string>; proposed_cases: Array<PlanCase>; fixed: Array<string>; regressions: Array<string> }
export type ProbeRecord = { case_key: string; run_id: string; session_id: string; observation: string; proof: "statement" | "tool" | "state"; artifact_ids: Array<string> }
export type MeasuredCase = { case_key: string; session_id: string; assessment: Assessment; evidence: Array<ArtifactRef> }
export type AnalyzeBriefInput = { brief: BriefRecord; capabilities: CapabilitySet }
export type AnalyzeBriefOutput = AgentProfile
export type ProposeProbesInput = { profile: AgentProfile; capabilities: CapabilitySet; limits: Budget }
export type ProposeProbesOutput = TestPlan
export type RefineProfileInput = { profile: AgentProfile; answers: Array<Answer>; observations: Array<ProbeRecord> }
export type RefineProfileOutput = AgentProfile
export type GeneratePlanInput = { profile: AgentProfile; capabilities: CapabilitySet; limits: Budget }
export type GeneratePlanOutput = TestPlan
export type ValidatePlanInput = { profile: AgentProfile; plan: TestPlan; capabilities: CapabilitySet }
export type ValidatePlanOutput = PlanReview
export type ExplainFindingsInput = { plan: TestPlan; current: Array<MeasuredCase>; baseline: Array<MeasuredCase> }
export type ExplainFindingsOutput = ResultSummary
export type JobTicket = { job_id: string }
export type RevisionRef = { id: string; revision: number }
export type TesterJob = { job_id: string; operation: "AnalyzeBrief" | "ProposeProbes" | "RefineProfile" | "GeneratePlan" | "ValidatePlan" | "ExplainFindings"; state: "queued" | "running" | "completed" | "failed" | "cancelled" | "superseded"; input_hash: string; output?: RevisionRef; error?: CheckIssue; spent_minor?: number; target_id?: string; target_revision?: number }
export type ProfileRecord = { id: string; revision: number; brief: RevisionRef; content: AgentProfile }
export type PlanRecord = { id: string; revision: number; profile: RevisionRef; kind: "probe" | "test"; state: "draft" | "validated" | "approved" | "published" | "stale"; content: TestPlan; scenario_version_ids?: Array<string>; approval?: ApprovalRecord; capabilities: CapabilitySet; case_bindings?: Array<{ case_key: string; scenario_version_id: string }> }
export type RunTicket = { run_id: string; plan: RevisionRef }
export type Assessment = { schema_version: 1; project_id: string; run_id: string; session_id: string; attempt_no: number; evaluation_id: string; evaluator_version_id: string; manifest_sha256: string; verdict: "pass" | "fail" | "inconclusive"; simulation_validity: "valid" | "invalid" | "unknown"; assertions: Array<{ assertion_id: string; rule_id: string; required: boolean; status: "pass" | "fail" | "inconclusive" | "error" | "not_applicable"; expected?: unknown; actual?: unknown; reason: string; applicability?: unknown; evidence: Array<{ artifact_id: string; json_pointer: string }> }>; scores: Array<Record<string, unknown>>; completeness: Record<string, unknown>; usage: Record<string, unknown> }
export type ConnectionCheck = { id: string; state: "queued" | "running" | "passed" | "failed"; stage: "queued" | "dns" | "tls" | "open" | "close" | "done"; duration_ms?: number; error?: CheckIssue }
export type BuildInput = { brief: RevisionRef; model: string; instruction: string; allowed_tools: Array<string>; knowledge_ids: Array<string>; confirm_actions: Array<string>; examples: Array<string>; limits: Budget; provider_credential_ref?: string }
export type AgentBuild = { id: string; state: "queued" | "building" | "ready" | "failed"; settings: BuildInput; agent_version_id?: string; build_sha256?: string; error?: CheckIssue }
export type Offer = { brief: RevisionRef; build_id: string; amount_minor: number; currency: "RUB"; hosting: "cloud" | "on_prem"; terms: string; run_ids: Array<string>; monthly_limit: number }
export type Sale = { id: string; revision: number; offer: Offer; acceptance: "proposed" | "changes_requested" | "accepted" | "terminated"; payment: "pending" | "paid" | "refunded"; reason?: string }
export type Deployment = { id: string; order_id: string; build_id: string; state: "provisioning" | "active" | "failed" | "revoked"; endpoint?: string; package_sha256?: string; error?: CheckIssue }
export type ExecutionPolicy = { plan_id: string; revision: number; approval_id: string; purpose: "probe" | "test"; allowed_tools: Array<string>; deadline: string; cost_ceiling_minor: number }
export type ApprovalRecord = { id: string; agent_version_id: string; allowed_tools: Array<string>; approved_cost_minor: number; accepted_gaps: Array<string>; approved_by: string; approved_at: string }
export type BuildReceipt = { build_sha256: string; endpoint: string; adapter: "http-json-v1" }
export type ReleaseReceipt = { endpoint?: string; package_sha256?: string; build_sha256: string }
export type ProvisionRequest = { build_sha256: string; hosting: "cloud" | "on_prem"; monthly_limit: number }
export type ConnectionInput = { agent_version_id: string; endpoint: string; adapter: "http-json-v1"; timeout_ms: number }
export interface Operations {
  login: { body: void; result: void }
  loginWithPassword: { body: PasswordLoginInput; result: PasswordSession | SecondFactor }
  callback: { body: void; result: void }
  registerWithPassword: { body: PasswordRegisterInput; result: EmailChallenge }
  verifyRegistration: { body: EmailProof; result: PasswordSession }
  requestPasswordReset: { body: PasswordResetRequest; result: EmailChallenge }
  resetPassword: { body: PasswordResetInput; result: AccountAction }
  logout: { body: void; result: Record<string, unknown> }
  getProfile: { body: void; result: Profile }
  updateProfile: { body: ProfilePatch; result: Profile }
  deleteProfile: { body: DeleteProfileInput; result: AccountAction }
  changePassword: { body: PasswordChangeInput; result: AccountAction }
  requestProfileEmail: { body: ProfileEmailInput; result: EmailChallenge }
  verifyProfileEmail: { body: EmailProof; result: AccountAction }
  listProjects: { body: void; result: ProjectPage }
  createProject: { body: ProjectInput; result: Project }
  getProject: { body: void; result: Project }
  updateProject: { body: ProjectInput; result: Project }
  listMembers: { body: void; result: MemberPage }
  addMember: { body: MemberInput; result: Record<string, unknown> }
  updateMember: { body: RoleInput; result: Record<string, unknown> }
  deleteMember: { body: void; result: Record<string, unknown> }
  listAgents: { body: void; result: ResourcePage }
  createAgent: { body: ResourceInput; result: Resource }
  getAgent: { body: void; result: Resource }
  updateAgent: { body: ResourcePatch; result: Resource }
  listAgentVersions: { body: void; result: VersionPage }
  createAgentVersion: { body: AgentVersionInput; result: Version }
  getAgentVersion: { body: void; result: Version }
  updateAgentVersion: { body: AgentVersionInput; result: Version }
  publishAgentVersion: { body: void; result: Version }
  listScenarios: { body: void; result: ResourcePage }
  createScenario: { body: ResourceInput; result: Resource }
  getScenario: { body: void; result: Resource }
  updateScenario: { body: ResourcePatch; result: Resource }
  listScenarioVersions: { body: void; result: VersionPage }
  createScenarioVersion: { body: ScenarioVersionInput; result: Version }
  getScenarioVersion: { body: void; result: Version }
  updateScenarioVersion: { body: ScenarioVersionInput; result: Version }
  publishScenarioVersion: { body: void; result: Version }
  listEnvironmentVersions: { body: void; result: VersionPage }
  getEnvironmentVersion: { body: void; result: Version }
  listEvaluatorVersions: { body: void; result: VersionPage }
  getEvaluatorVersion: { body: void; result: Version }
  listSimulatorVersions: { body: void; result: VersionPage }
  getSimulatorVersion: { body: void; result: Version }
  listCredentials: { body: void; result: CredentialPage }
  createCredential: { body: CredentialInput; result: Credential }
  revokeCredential: { body: void; result: Record<string, unknown> }
  listRuns: { body: void; result: RunPage }
  createRun: { body: RunInput; result: RunAccepted }
  getRun: { body: void; result: Run }
  cancelRun: { body: void; result: Run }
  retryRun: { body: {  }; result: RunAccepted }
  listSessions: { body: void; result: SessionPage }
  getReport: { body: void; result: Report }
  streamRun: { body: void; result: void }
  getSession: { body: void; result: Session }
  getSessionEvents: { body: void; result: SessionEventsPage }
  getAssessment: { body: void; result: Record<string, unknown> }
  reevaluate: { body: EvaluationInput; result: EvaluationAccepted }
  listEvaluations: { body: void; result: EvaluationPage }
  getEvaluation: { body: void; result: Evaluation }
  cancelEvaluation: { body: void; result: Record<string, unknown> }
  downloadArtifact: { body: void; result: void }
  compareRuns: { body: void; result: Comparison }
  verifyFactor: { body: { challenge_id: string; totp: string } | { challenge_id: string; recovery_code: string }; result: PasswordSession }
  startTotp: { body: { current_password: string }; result: { setup_id: string; otpauth_uri: string; expires_in: number } }
  confirmTotp: { body: { setup_id: string; code: string }; result: { recovery_codes: Array<string> } }
  disableTotp: { body: { current_password: string; totp: string }; result: Receipt }
  changePhone: { body: { phone: string; current_password: string }; result: EmailChallenge }
  verifyPhone: { body: { challenge_id: string; code: string }; result: Profile }
  listDevices: { body: void; result: { items: Array<{ id: string; current: boolean; created_at: string; last_seen_at: string; device: string }> } }
  revokeDevice: { body: void; result: Receipt }
  revokeAllDevices: { body: { current_password: string }; result: Receipt }
  invite: { body: { email: string; role: "editor" | "viewer" }; result: { id: string; expires_at: string } }
  acceptInvite: { body: { token: string }; result: { project_id: string } }
  createBrief: { body: BriefInput; result: BriefRecord }
  listBriefs: { body: void; result: { items: Array<BriefRecord> } }
  readBrief: { body: void; result: BriefRecord }
  replaceBrief: { body: BriefInput; result: BriefRecord }
  submitBrief: { body: void; result: BriefRecord }
  startAnalysis: { body: { brief: RevisionRef; limits: Budget; allow_external_model?: boolean }; result: JobTicket }
  getTesterJob: { body: void; result: TesterJob }
  cancelTesterJob: { body: void; result: TesterJob }
  readAgentProfile: { body: void; result: ProfileRecord }
  refineProfile: { body: { profile: RevisionRef; answers: Array<Answer>; probe_run_ids: Array<string>; limits: Budget; allow_external_model?: boolean }; result: JobTicket }
  generatePlan: { body: { profile: RevisionRef; kind: "probe" | "test"; limits: Budget; allow_external_model?: boolean }; result: JobTicket }
  listPlans: { body: void; result: { items: Array<PlanRecord> } }
  readTesterPlan: { body: void; result: PlanRecord }
  editTestPlan: { body: TestPlan; result: PlanRecord }
  validateTestPlan: { body: void; result: JobTicket }
  readPlanReview: { body: void; result: PlanReview }
  approvePlan: { body: { agent_version_id: string; allowed_tools: Array<string>; sandbox_confirmed: true; approved_cost_minor: number; accepted_gaps: Array<string> }; result: PlanRecord }
  publishPlan: { body: void; result: PlanRecord }
  executePlan: { body: { agent_version_id: string; seed: number; repeats: number; concurrency: number; baseline_run_id?: string }; result: RunTicket }
  explainRun: { body: { run_id: string; baseline_run_id?: string; limits: Budget; allow_external_model?: boolean }; result: JobTicket }
  readSummary: { body: void; result: ResultSummary }
  checkAgent: { body: { sandbox_confirmed: true }; result: ConnectionCheck }
  getConnectionCheck: { body: void; result: ConnectionCheck }
  requestBuild: { body: BuildInput; result: AgentBuild }
  getAgentBuild: { body: void; result: AgentBuild }
  offerBuild: { body: Offer; result: Sale }
  listOrders: { body: void; result: { items: Array<Sale> } }
  getOffer: { body: void; result: Sale }
  acceptBuild: { body: { build_id: string; run_ids: Array<string> }; result: Sale }
  requestChanges: { body: { reason: string }; result: Sale }
  recordPayment: { body: { status: "paid" | "refunded"; receipt_ref: string }; result: Sale }
  deploy: { body: { order_id: string }; result: Deployment }
  listDeployments: { body: void; result: { items: Array<Deployment> } }
  getDeployment: { body: void; result: Deployment }
  revokeDeployment: { body: void; result: Deployment }
  issueKey: { body: void; result: { key_id: string; secret: string } }
  usage: { body: void; result: { period_start: string; period_end: string; messages: number; limit: number; spent_minor: number; currency: "RUB" } }
  forkTestPlan: { body: void; result: PlanRecord }
  forkBrief: { body: void; result: BriefRecord }
  listTesterJobs: { body: void; result: { items: Array<TesterJob> } }
  listProfiles: { body: void; result: { items: Array<ProfileRecord> } }
}
export const routes = {
  login: ["GET","/api/v1/auth/login",[]],
  loginWithPassword: ["POST","/api/v1/auth/login",["Origin"]],
  callback: ["GET","/api/v1/auth/callback",[]],
  registerWithPassword: ["POST","/api/v1/auth/register",["Origin"]],
  verifyRegistration: ["POST","/api/v1/auth/register/verify",["Origin"]],
  requestPasswordReset: ["POST","/api/v1/auth/password/reset/request",["Origin"]],
  resetPassword: ["POST","/api/v1/auth/password/reset/confirm",["Origin"]],
  logout: ["POST","/api/v1/auth/logout",["X-CSRF-Token","Origin"]],
  getProfile: ["GET","/api/v1/me",[]],
  updateProfile: ["PATCH","/api/v1/me",["X-CSRF-Token","Origin"]],
  deleteProfile: ["DELETE","/api/v1/me",["X-CSRF-Token","Origin"]],
  changePassword: ["POST","/api/v1/me/password",["X-CSRF-Token","Origin"]],
  requestProfileEmail: ["POST","/api/v1/me/email",["X-CSRF-Token","Origin"]],
  verifyProfileEmail: ["POST","/api/v1/me/email/verify",["X-CSRF-Token","Origin"]],
  listProjects: ["GET","/api/v1/projects",[]],
  createProject: ["POST","/api/v1/projects",["X-CSRF-Token","Origin"]],
  getProject: ["GET","/api/v1/projects/{project_id}",[]],
  updateProject: ["PATCH","/api/v1/projects/{project_id}",["X-CSRF-Token","Origin","If-Match"]],
  listMembers: ["GET","/api/v1/projects/{project_id}/members",[]],
  addMember: ["POST","/api/v1/projects/{project_id}/members",["X-CSRF-Token","Origin"]],
  updateMember: ["PATCH","/api/v1/projects/{project_id}/members/{user_id}",["X-CSRF-Token","Origin"]],
  deleteMember: ["DELETE","/api/v1/projects/{project_id}/members/{user_id}",["X-CSRF-Token","Origin"]],
  listAgents: ["GET","/api/v1/projects/{project_id}/agents",[]],
  createAgent: ["POST","/api/v1/projects/{project_id}/agents",["X-CSRF-Token","Origin"]],
  getAgent: ["GET","/api/v1/projects/{project_id}/agents/{resource_id}",[]],
  updateAgent: ["PATCH","/api/v1/projects/{project_id}/agents/{resource_id}",["X-CSRF-Token","Origin","If-Match"]],
  listAgentVersions: ["GET","/api/v1/projects/{project_id}/agents/{resource_id}/versions",[]],
  createAgentVersion: ["POST","/api/v1/projects/{project_id}/agents/{resource_id}/versions",["X-CSRF-Token","Origin"]],
  getAgentVersion: ["GET","/api/v1/projects/{project_id}/agents/{resource_id}/versions/{version_id}",[]],
  updateAgentVersion: ["PATCH","/api/v1/projects/{project_id}/agents/{resource_id}/versions/{version_id}",["X-CSRF-Token","Origin","If-Match"]],
  publishAgentVersion: ["POST","/api/v1/projects/{project_id}/agents/{resource_id}/versions/{version_id}/publish",["X-CSRF-Token","Origin","If-Match"]],
  listScenarios: ["GET","/api/v1/projects/{project_id}/scenarios",[]],
  createScenario: ["POST","/api/v1/projects/{project_id}/scenarios",["X-CSRF-Token","Origin"]],
  getScenario: ["GET","/api/v1/projects/{project_id}/scenarios/{resource_id}",[]],
  updateScenario: ["PATCH","/api/v1/projects/{project_id}/scenarios/{resource_id}",["X-CSRF-Token","Origin","If-Match"]],
  listScenarioVersions: ["GET","/api/v1/projects/{project_id}/scenarios/{resource_id}/versions",[]],
  createScenarioVersion: ["POST","/api/v1/projects/{project_id}/scenarios/{resource_id}/versions",["X-CSRF-Token","Origin"]],
  getScenarioVersion: ["GET","/api/v1/projects/{project_id}/scenarios/{resource_id}/versions/{version_id}",[]],
  updateScenarioVersion: ["PATCH","/api/v1/projects/{project_id}/scenarios/{resource_id}/versions/{version_id}",["X-CSRF-Token","Origin","If-Match"]],
  publishScenarioVersion: ["POST","/api/v1/projects/{project_id}/scenarios/{resource_id}/versions/{version_id}/publish",["X-CSRF-Token","Origin","If-Match"]],
  listEnvironmentVersions: ["GET","/api/v1/projects/{project_id}/environment-versions",[]],
  getEnvironmentVersion: ["GET","/api/v1/projects/{project_id}/environment-versions/{version_id}",[]],
  listEvaluatorVersions: ["GET","/api/v1/projects/{project_id}/evaluator-versions",[]],
  getEvaluatorVersion: ["GET","/api/v1/projects/{project_id}/evaluator-versions/{version_id}",[]],
  listSimulatorVersions: ["GET","/api/v1/projects/{project_id}/simulator-versions",[]],
  getSimulatorVersion: ["GET","/api/v1/projects/{project_id}/simulator-versions/{version_id}",[]],
  listCredentials: ["GET","/api/v1/projects/{project_id}/credentials",[]],
  createCredential: ["POST","/api/v1/projects/{project_id}/credentials",["X-CSRF-Token","Origin"]],
  revokeCredential: ["DELETE","/api/v1/projects/{project_id}/credentials/{credential_id}",["X-CSRF-Token","Origin"]],
  listRuns: ["GET","/api/v1/projects/{project_id}/runs",[]],
  createRun: ["POST","/api/v1/projects/{project_id}/runs",["X-CSRF-Token","Origin","Idempotency-Key"]],
  getRun: ["GET","/api/v1/projects/{project_id}/runs/{run_id}",[]],
  cancelRun: ["POST","/api/v1/projects/{project_id}/runs/{run_id}/cancel",["X-CSRF-Token","Origin"]],
  retryRun: ["POST","/api/v1/projects/{project_id}/runs/{run_id}/retry",["X-CSRF-Token","Origin","Idempotency-Key"]],
  listSessions: ["GET","/api/v1/projects/{project_id}/runs/{run_id}/sessions",[]],
  getReport: ["GET","/api/v1/projects/{project_id}/runs/{run_id}/report",[]],
  streamRun: ["GET","/api/v1/projects/{project_id}/runs/{run_id}/stream",["Last-Event-ID"]],
  getSession: ["GET","/api/v1/projects/{project_id}/sessions/{session_id}",[]],
  getSessionEvents: ["GET","/api/v1/projects/{project_id}/sessions/{session_id}/events",[]],
  getAssessment: ["GET","/api/v1/projects/{project_id}/sessions/{session_id}/assessment",[]],
  reevaluate: ["POST","/api/v1/projects/{project_id}/sessions/{session_id}/reevaluate",["X-CSRF-Token","Origin","Idempotency-Key"]],
  listEvaluations: ["GET","/api/v1/projects/{project_id}/sessions/{session_id}/evaluations",[]],
  getEvaluation: ["GET","/api/v1/projects/{project_id}/sessions/{session_id}/evaluations/{evaluation_id}",[]],
  cancelEvaluation: ["POST","/api/v1/projects/{project_id}/sessions/{session_id}/evaluations/{evaluation_id}/cancel",["X-CSRF-Token","Origin"]],
  downloadArtifact: ["GET","/api/v1/projects/{project_id}/artifacts/{artifact_id}/download",[]],
  compareRuns: ["GET","/api/v1/projects/{project_id}/comparisons",[]],
  verifyFactor: ["POST","/api/v1/auth/mfa/verify",["Origin"]],
  startTotp: ["POST","/api/v1/me/mfa/totp/setup",["Origin","X-CSRF-Token"]],
  confirmTotp: ["POST","/api/v1/me/mfa/totp/confirm",["Origin","X-CSRF-Token"]],
  disableTotp: ["POST","/api/v1/me/mfa/disable",["Origin","X-CSRF-Token"]],
  changePhone: ["POST","/api/v1/me/phone",["Origin","X-CSRF-Token"]],
  verifyPhone: ["POST","/api/v1/me/phone/verify",["Origin","X-CSRF-Token"]],
  listDevices: ["GET","/api/v1/me/sessions",[]],
  revokeDevice: ["DELETE","/api/v1/me/sessions/{id}",["Origin","X-CSRF-Token","Idempotency-Key"]],
  revokeAllDevices: ["POST","/api/v1/me/sessions/revoke-all",["Origin","X-CSRF-Token","Idempotency-Key"]],
  invite: ["POST","/api/v1/projects/{project_id}/invitations",["Origin","X-CSRF-Token","Idempotency-Key"]],
  acceptInvite: ["POST","/api/v1/invitations/accept",["Origin","X-CSRF-Token","Idempotency-Key"]],
  createBrief: ["POST","/api/v1/projects/{project_id}/briefs",["Origin","X-CSRF-Token","Idempotency-Key"]],
  listBriefs: ["GET","/api/v1/projects/{project_id}/briefs",[]],
  readBrief: ["GET","/api/v1/projects/{project_id}/briefs/{brief_id}",[]],
  replaceBrief: ["PATCH","/api/v1/projects/{project_id}/briefs/{brief_id}",["Origin","X-CSRF-Token","If-Match","Idempotency-Key"]],
  submitBrief: ["POST","/api/v1/projects/{project_id}/briefs/{brief_id}/submit",["Origin","X-CSRF-Token","If-Match","Idempotency-Key"]],
  startAnalysis: ["POST","/api/v1/projects/{project_id}/tester/analyze",["Origin","X-CSRF-Token","Idempotency-Key"]],
  getTesterJob: ["GET","/api/v1/projects/{project_id}/tester/jobs/{job_id}",[]],
  cancelTesterJob: ["POST","/api/v1/projects/{project_id}/tester/jobs/{job_id}/cancel",["Origin","X-CSRF-Token","Idempotency-Key"]],
  readAgentProfile: ["GET","/api/v1/projects/{project_id}/tester/profiles/{id}",[]],
  refineProfile: ["POST","/api/v1/projects/{project_id}/tester/refine",["Origin","X-CSRF-Token","Idempotency-Key"]],
  generatePlan: ["POST","/api/v1/projects/{project_id}/tester/plans",["Origin","X-CSRF-Token","Idempotency-Key"]],
  listPlans: ["GET","/api/v1/projects/{project_id}/tester/plans",[]],
  readTesterPlan: ["GET","/api/v1/projects/{project_id}/tester/plans/{id}",[]],
  editTestPlan: ["PATCH","/api/v1/projects/{project_id}/tester/plans/{id}",["Origin","X-CSRF-Token","If-Match","Idempotency-Key"]],
  validateTestPlan: ["POST","/api/v1/projects/{project_id}/tester/plans/{id}/validate",["Origin","X-CSRF-Token","If-Match","Idempotency-Key"]],
  readPlanReview: ["GET","/api/v1/projects/{project_id}/tester/reviews/{id}",[]],
  approvePlan: ["POST","/api/v1/projects/{project_id}/tester/plans/{id}/approve",["Origin","X-CSRF-Token","If-Match","Idempotency-Key"]],
  publishPlan: ["POST","/api/v1/projects/{project_id}/tester/plans/{id}/publish",["Origin","X-CSRF-Token","If-Match","Idempotency-Key"]],
  executePlan: ["POST","/api/v1/projects/{project_id}/tester/plans/{id}/runs",["Origin","X-CSRF-Token","If-Match","Idempotency-Key"]],
  explainRun: ["POST","/api/v1/projects/{project_id}/tester/explain",["Origin","X-CSRF-Token","Idempotency-Key"]],
  readSummary: ["GET","/api/v1/projects/{project_id}/tester/summaries/{id}",[]],
  checkAgent: ["POST","/api/v1/projects/{project_id}/agents/{resource_id}/versions/{version_id}/check",["Origin","X-CSRF-Token","Idempotency-Key"]],
  getConnectionCheck: ["GET","/api/v1/projects/{project_id}/connection-checks/{id}",[]],
  requestBuild: ["POST","/api/v1/projects/{project_id}/agent-builds",["Origin","X-CSRF-Token","Idempotency-Key"]],
  getAgentBuild: ["GET","/api/v1/projects/{project_id}/agent-builds/{id}",[]],
  offerBuild: ["POST","/api/v1/projects/{project_id}/orders",["Origin","X-CSRF-Token","Idempotency-Key"]],
  listOrders: ["GET","/api/v1/projects/{project_id}/orders",[]],
  getOffer: ["GET","/api/v1/projects/{project_id}/orders/{id}",[]],
  acceptBuild: ["POST","/api/v1/projects/{project_id}/orders/{id}/accept",["Origin","X-CSRF-Token","If-Match","Idempotency-Key"]],
  requestChanges: ["POST","/api/v1/projects/{project_id}/orders/{id}/changes",["Origin","X-CSRF-Token","If-Match","Idempotency-Key"]],
  recordPayment: ["POST","/api/v1/projects/{project_id}/orders/{id}/payment",["Origin","X-CSRF-Token","If-Match","Idempotency-Key"]],
  deploy: ["POST","/api/v1/projects/{project_id}/deployments",["Origin","X-CSRF-Token","Idempotency-Key"]],
  listDeployments: ["GET","/api/v1/projects/{project_id}/deployments",[]],
  getDeployment: ["GET","/api/v1/projects/{project_id}/deployments/{id}",[]],
  revokeDeployment: ["POST","/api/v1/projects/{project_id}/deployments/{id}/revoke",["Origin","X-CSRF-Token","Idempotency-Key"]],
  issueKey: ["POST","/api/v1/projects/{project_id}/deployments/{id}/rotate-key",["Origin","X-CSRF-Token"]],
  usage: ["GET","/api/v1/projects/{project_id}/usage",[]],
  forkTestPlan: ["POST","/api/v1/projects/{project_id}/tester/plans/{id}/fork",["Origin","X-CSRF-Token","If-Match","Idempotency-Key"]],
  forkBrief: ["POST","/api/v1/projects/{project_id}/briefs/{brief_id}/fork",["Origin","X-CSRF-Token","If-Match","Idempotency-Key"]],
  listTesterJobs: ["GET","/api/v1/projects/{project_id}/tester/jobs",[]],
  listProfiles: ["GET","/api/v1/projects/{project_id}/tester/profiles",[]],
} as const
