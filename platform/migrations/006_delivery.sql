-- Agent builds, commercial orders, deployments, client keys and usage accounting.
CREATE TABLE operator_assignments (
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE, project_id uuid NOT NULL REFERENCES projects,
    granted_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (user_id, project_id)
);
CREATE TABLE agent_builds (
    id uuid PRIMARY KEY, project_id uuid NOT NULL REFERENCES projects, settings jsonb NOT NULL, task_id uuid NOT NULL,
    build_sha256 text, agent_version_id uuid REFERENCES versions, requested_by uuid NOT NULL, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE sales (
    id uuid PRIMARY KEY, project_id uuid NOT NULL REFERENCES projects, revision integer NOT NULL DEFAULT 1, offer jsonb NOT NULL,
    acceptance text NOT NULL DEFAULT 'proposed' CHECK (acceptance IN ('proposed','changes_requested','accepted','terminated')),
    payment text NOT NULL DEFAULT 'pending' CHECK (payment IN ('pending','paid','refunded')), reason text, accepted_build_sha256 text,
    accepted_by uuid, accepted_at timestamptz, created_by uuid NOT NULL, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE sale_history (
    sale_id uuid NOT NULL REFERENCES sales, revision integer NOT NULL, action text NOT NULL, actor uuid NOT NULL, detail jsonb NOT NULL,
    at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (sale_id, revision)
);
CREATE TABLE deployments (
    id uuid PRIMARY KEY, project_id uuid NOT NULL REFERENCES projects, order_id uuid NOT NULL REFERENCES sales, build_id uuid NOT NULL REFERENCES agent_builds,
    build_sha256 text NOT NULL, hosting text NOT NULL, monthly_limit bigint NOT NULL,
    state text NOT NULL DEFAULT 'provisioning' CHECK (state IN ('provisioning','active','failed','revoked')),
    endpoint text, package_sha256 text, error jsonb, created_at timestamptz NOT NULL DEFAULT now(), revoked_at timestamptz
);
CREATE UNIQUE INDEX one_live_deployment ON deployments(order_id) WHERE state IN ('provisioning','active');
CREATE TABLE deployment_keys (
    id uuid PRIMARY KEY, deployment_id uuid NOT NULL REFERENCES deployments, key_hash text NOT NULL UNIQUE, created_by uuid NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(), revoked_at timestamptz
);
CREATE UNIQUE INDEX one_live_key ON deployment_keys(deployment_id) WHERE revoked_at IS NULL;
CREATE TABLE deployment_conversations (
    deployment_id uuid NOT NULL REFERENCES deployments, id uuid NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), PRIMARY KEY (deployment_id, id)
);
CREATE TABLE deployment_messages (
    deployment_id uuid NOT NULL REFERENCES deployments, conversation_id uuid NOT NULL, external_message_id text NOT NULL, body_sha256 text NOT NULL,
    key_id uuid NOT NULL, spent_minor bigint NOT NULL DEFAULT 0, created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (deployment_id, conversation_id, external_message_id)
);
CREATE INDEX deployment_messages_period ON deployment_messages(deployment_id, created_at);
INSERT INTO schema_migrations(version) VALUES(6);
