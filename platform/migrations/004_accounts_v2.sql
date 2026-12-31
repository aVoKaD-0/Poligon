-- Phones, second factor, devices, invitations and project settings. Existing user IDs are unchanged.
ALTER TABLE users ADD COLUMN phone text UNIQUE CHECK (phone ~ '^\+[1-9][0-9]{7,14}$');
ALTER TABLE users ADD COLUMN phone_verified_at timestamptz;
ALTER TABLE users ADD COLUMN totp_secret bytea;
ALTER TABLE users ADD COLUMN totp_enabled_at timestamptz;
ALTER TABLE users ADD COLUMN totp_last_step bigint NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN mfa_failures integer NOT NULL DEFAULT 0;
ALTER TABLE users ADD COLUMN mfa_locked_until timestamptz;
ALTER TABLE users ADD CONSTRAINT verified_phone_account CHECK ((phone IS NULL) = (phone_verified_at IS NULL));
ALTER TABLE users ADD CONSTRAINT totp_account CHECK ((totp_secret IS NULL) = (totp_enabled_at IS NULL));

ALTER TABLE web_sessions ADD COLUMN id uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE;
ALTER TABLE web_sessions ADD COLUMN created_at timestamptz NOT NULL DEFAULT now();
ALTER TABLE web_sessions ADD COLUMN last_seen_at timestamptz NOT NULL DEFAULT now();
ALTER TABLE web_sessions ADD COLUMN device text NOT NULL DEFAULT 'Неизвестное устройство';
ALTER TABLE web_sessions ADD COLUMN factor_verified_at timestamptz;

-- The email column of a challenge holds the normalized destination of either channel.
ALTER TABLE account_email_challenges ADD COLUMN channel text NOT NULL DEFAULT 'email' CHECK (channel IN ('email','sms'));
ALTER TABLE account_email_challenges DROP CONSTRAINT account_email_challenges_purpose_check;
ALTER TABLE account_email_challenges ADD CONSTRAINT account_email_challenges_purpose_check CHECK (purpose IN ('register','reset','email','phone'));
CREATE TABLE sms_daily_usage (day date PRIMARY KEY, sent integer NOT NULL);

CREATE TABLE totp_setups (
    id uuid PRIMARY KEY, user_id uuid NOT NULL UNIQUE REFERENCES users ON DELETE CASCADE,
    secret bytea NOT NULL, attempts integer NOT NULL DEFAULT 0, expires_at timestamptz NOT NULL
);
CREATE TABLE recovery_codes (
    user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE, code_hash bytea NOT NULL, used_at timestamptz,
    PRIMARY KEY (user_id, code_hash)
);
CREATE TABLE login_challenges (
    id uuid PRIMARY KEY, user_id uuid NOT NULL REFERENCES users ON DELETE CASCADE, auth_revision bigint NOT NULL,
    attempts integer NOT NULL DEFAULT 0, consumed boolean NOT NULL DEFAULT false, expires_at timestamptz NOT NULL
);
CREATE INDEX login_challenges_expiry ON login_challenges(expires_at);

ALTER TABLE projects ADD COLUMN description text NOT NULL DEFAULT '';
ALTER TABLE projects ADD COLUMN timezone text NOT NULL DEFAULT 'Europe/Moscow';
ALTER TABLE projects ADD COLUMN archived boolean NOT NULL DEFAULT false;

CREATE TABLE project_invitations (
    id uuid PRIMARY KEY, project_id uuid NOT NULL REFERENCES projects, email text NOT NULL,
    role text NOT NULL CHECK (role IN ('editor','viewer')), token_hash text NOT NULL UNIQUE,
    invited_by uuid NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), expires_at timestamptz NOT NULL,
    accepted_by uuid, accepted_at timestamptz, revoked_at timestamptz
);
CREATE INDEX project_invitations_project ON project_invitations(project_id, email);

-- Outgoing letters: recipient and body are encrypted, the text is erased after delivery.
CREATE TABLE account_messages (
    id uuid PRIMARY KEY, purpose text NOT NULL, subject text NOT NULL, recipient bytea NOT NULL, body bytea,
    state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','sent','failed')), attempts integer NOT NULL DEFAULT 0,
    next_at timestamptz NOT NULL DEFAULT now(), expires_at timestamptz NOT NULL, created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX account_messages_queue ON account_messages(next_at) WHERE state = 'queued';

-- 2.2 commands: a key belongs to one user and to one exact request for 24 hours.
CREATE TABLE api_idempotency (
    actor uuid NOT NULL, key uuid NOT NULL, method text NOT NULL, path text NOT NULL, body_sha256 text NOT NULL,
    status integer NOT NULL, response jsonb NOT NULL, expires_at timestamptz NOT NULL, PRIMARY KEY (actor, key)
);
CREATE INDEX api_idempotency_expiry ON api_idempotency(expires_at);

INSERT INTO schema_migrations(version) VALUES(4);
