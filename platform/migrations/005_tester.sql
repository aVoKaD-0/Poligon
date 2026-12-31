-- AI tester: briefs, background tasks, profiles, plans, consent, runs under a plan and budget.
ALTER TABLE projects ADD COLUMN external_model_allowed boolean NOT NULL DEFAULT false;
ALTER TABLE projects ADD COLUMN tester_monthly_budget_minor bigint CHECK (tester_monthly_budget_minor >= 0);
ALTER TABLE execution_attempts ADD COLUMN evidence_refs jsonb NOT NULL DEFAULT '[]';

CREATE FUNCTION protect_revision() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
    IF TG_OP = 'DELETE' OR NEW.content IS DISTINCT FROM OLD.content THEN RAISE EXCEPTION 'stored revisions are immutable'; END IF;
    RETURN NEW; END $$;

CREATE TABLE briefs (
    id uuid PRIMARY KEY, project_id uuid NOT NULL REFERENCES projects, revision integer NOT NULL DEFAULT 1,
    forked_from uuid, created_by uuid NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), UNIQUE (project_id, id)
);
CREATE TABLE brief_revisions (
    brief_id uuid NOT NULL REFERENCES briefs, revision integer NOT NULL, state text NOT NULL CHECK (state IN ('draft','submitted')),
    content jsonb NOT NULL, author uuid NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), submitted_at timestamptz,
    consent_by uuid, consent_at timestamptz, PRIMARY KEY (brief_id, revision)
);
CREATE TRIGGER immutable_brief BEFORE UPDATE OR DELETE ON brief_revisions FOR EACH ROW EXECUTE FUNCTION protect_revision();

CREATE TABLE tasks (
    id uuid PRIMARY KEY, project_id uuid NOT NULL REFERENCES projects, service text NOT NULL CHECK (service IN ('tester','connection','delivery')),
    operation text NOT NULL, object_id uuid NOT NULL, actor uuid NOT NULL,
    state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','running','completed','failed','cancelled','superseded')),
    input bytea NOT NULL, input_sha256 text NOT NULL, context jsonb NOT NULL DEFAULT '{}',
    max_cost_minor bigint NOT NULL DEFAULT 0, allow_external_model boolean NOT NULL DEFAULT false,
    deadline_seconds integer NOT NULL, deadline timestamptz, trace_id text NOT NULL,
    target_id uuid, target_revision integer, output_id uuid, output_revision integer, error jsonb,
    spent_minor bigint, cost_uncertain boolean NOT NULL DEFAULT false, output_sha256 text,
    calls integer NOT NULL DEFAULT 0, failures integer NOT NULL DEFAULT 0, next_at timestamptz NOT NULL DEFAULT now(), sent_at timestamptz,
    worker_id uuid, lease_expiry timestamptz, cancel_pending boolean NOT NULL DEFAULT false, cancel_attempts integer NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(), finished_at timestamptz
);
CREATE INDEX tasks_queue ON tasks(state, next_at, lease_expiry);
CREATE INDEX tasks_project ON tasks(project_id, created_at);
CREATE FUNCTION protect_task_input() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
    IF NEW.input IS DISTINCT FROM OLD.input OR NEW.input_sha256 IS DISTINCT FROM OLD.input_sha256 THEN RAISE EXCEPTION 'task input is immutable'; END IF;
    RETURN NEW; END $$;
CREATE TRIGGER immutable_task_input BEFORE UPDATE ON tasks FOR EACH ROW EXECUTE FUNCTION protect_task_input();
CREATE TABLE task_transitions (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY, task_id uuid NOT NULL REFERENCES tasks, from_state text, to_state text NOT NULL,
    reason text NOT NULL DEFAULT '', at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX task_transitions_task ON task_transitions(task_id);
CREATE FUNCTION log_task_transition() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
    IF TG_OP = 'INSERT' THEN INSERT INTO task_transitions(task_id, to_state) VALUES (NEW.id, NEW.state);
    ELSIF NEW.state <> OLD.state THEN INSERT INTO task_transitions(task_id, from_state, to_state, reason) VALUES (NEW.id, OLD.state, NEW.state, coalesce(NEW.error->>'code','')); END IF;
    RETURN NULL; END $$;
CREATE TRIGGER task_history AFTER INSERT OR UPDATE ON tasks FOR EACH ROW EXECUTE FUNCTION log_task_transition();

CREATE TABLE profiles (
    id uuid PRIMARY KEY, project_id uuid NOT NULL REFERENCES projects, revision integer NOT NULL DEFAULT 1,
    brief_id uuid NOT NULL REFERENCES briefs, brief_revision integer NOT NULL, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE profile_revisions (
    profile_id uuid NOT NULL REFERENCES profiles, revision integer NOT NULL, content jsonb NOT NULL, task_id uuid NOT NULL REFERENCES tasks,
    author uuid NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (profile_id, revision)
);
CREATE TRIGGER immutable_profile BEFORE UPDATE OR DELETE ON profile_revisions FOR EACH ROW EXECUTE FUNCTION protect_revision();

CREATE TABLE plans (
    id uuid PRIMARY KEY, project_id uuid NOT NULL REFERENCES projects, revision integer NOT NULL DEFAULT 1,
    kind text NOT NULL CHECK (kind IN ('probe','test')),
    state text NOT NULL DEFAULT 'draft' CHECK (state IN ('draft','validated','approved','published','stale')),
    profile_id uuid NOT NULL REFERENCES profiles, profile_revision integer NOT NULL, capabilities jsonb NOT NULL,
    forked_from uuid, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX plans_profile ON plans(profile_id);
CREATE TABLE plan_revisions (
    plan_id uuid NOT NULL REFERENCES plans, revision integer NOT NULL, content jsonb NOT NULL, author uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (plan_id, revision)
);
CREATE TRIGGER immutable_plan BEFORE UPDATE OR DELETE ON plan_revisions FOR EACH ROW EXECUTE FUNCTION protect_revision();
CREATE TABLE plan_reviews (
    id uuid PRIMARY KEY, project_id uuid NOT NULL, plan_id uuid NOT NULL REFERENCES plans, plan_revision integer NOT NULL,
    task_id uuid NOT NULL REFERENCES tasks, content jsonb NOT NULL, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER immutable_review BEFORE UPDATE OR DELETE ON plan_reviews FOR EACH ROW EXECUTE FUNCTION protect_revision();
CREATE TABLE plan_approvals (
    id uuid PRIMARY KEY, plan_id uuid NOT NULL REFERENCES plans, plan_revision integer NOT NULL, content_sha256 text NOT NULL,
    capabilities_sha256 text NOT NULL, agent_version_id uuid NOT NULL, agent_sha256 text NOT NULL, allowed_tools jsonb NOT NULL,
    approved_cost_minor bigint NOT NULL CHECK (approved_cost_minor >= 0), accepted_gaps jsonb NOT NULL,
    approved_by uuid NOT NULL, approved_at timestamptz NOT NULL DEFAULT now(), revoked_at timestamptz
);
CREATE UNIQUE INDEX one_active_approval ON plan_approvals(plan_id) WHERE revoked_at IS NULL;
CREATE TABLE plan_bindings (
    plan_id uuid NOT NULL REFERENCES plans, plan_revision integer NOT NULL, case_key text NOT NULL,
    resource_id uuid NOT NULL REFERENCES resources, dataset_item_id uuid NOT NULL, source_sha256 text NOT NULL,
    scenario_version_id uuid REFERENCES versions, reused boolean NOT NULL DEFAULT false, PRIMARY KEY (plan_id, plan_revision, case_key)
);
CREATE INDEX plan_bindings_version ON plan_bindings(scenario_version_id);
CREATE INDEX plan_bindings_resource ON plan_bindings(resource_id);
CREATE TABLE plan_runs (
    run_id uuid PRIMARY KEY REFERENCES runs, plan_id uuid NOT NULL REFERENCES plans, plan_revision integer NOT NULL,
    approval_id uuid NOT NULL REFERENCES plan_approvals, baseline_run_id uuid REFERENCES runs, session_share_minor bigint NOT NULL,
    reserved_minor bigint NOT NULL, spent_minor bigint, cost_uncertain boolean NOT NULL DEFAULT false, settled_at timestamptz
);
CREATE INDEX plan_runs_approval ON plan_runs(approval_id);
CREATE TABLE result_summaries (
    id uuid PRIMARY KEY, project_id uuid NOT NULL, run_id uuid NOT NULL REFERENCES runs, baseline_run_id uuid REFERENCES runs,
    task_id uuid NOT NULL REFERENCES tasks, content jsonb NOT NULL, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TRIGGER immutable_summary BEFORE UPDATE OR DELETE ON result_summaries FOR EACH ROW EXECUTE FUNCTION protect_revision();

CREATE TABLE connection_checks (
    id uuid PRIMARY KEY, project_id uuid NOT NULL REFERENCES projects, agent_version_id uuid NOT NULL REFERENCES versions,
    task_id uuid NOT NULL, requested_by uuid NOT NULL, result jsonb, created_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO schema_migrations(version) VALUES(5);
