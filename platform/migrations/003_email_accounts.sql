ALTER TABLE users ADD COLUMN email text UNIQUE;
ALTER TABLE users ADD COLUMN email_verified_at timestamptz;
ALTER TABLE users ADD COLUMN created_at timestamptz;
ALTER TABLE users ALTER COLUMN created_at SET DEFAULT now();
ALTER TABLE users ADD COLUMN auth_revision bigint NOT NULL DEFAULT 0;
ALTER TABLE users ADD CONSTRAINT verified_email_account CHECK (
    (email IS NULL AND email_verified_at IS NULL)
    OR (issuer = 'platform-password' AND email IS NOT NULL AND email_verified_at IS NOT NULL)
);
CREATE INDEX web_sessions_user ON web_sessions(user_id);

CREATE TABLE account_email_challenges (
    id uuid PRIMARY KEY,
    purpose text NOT NULL CHECK (purpose IN ('register', 'reset', 'email')),
    email text NOT NULL,
    user_id uuid,
    auth_revision bigint NOT NULL DEFAULT 0,
    nickname text,
    password_digest bytea,
    proof bytea NOT NULL,
    attempts integer NOT NULL DEFAULT 0,
    issued_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL DEFAULT now() + interval '10 minutes',
    window_start timestamptz NOT NULL DEFAULT now(),
    sends integer NOT NULL DEFAULT 1,
    consumed boolean NOT NULL DEFAULT false,
    UNIQUE (purpose, email)
);
CREATE INDEX account_email_challenges_window ON account_email_challenges(window_start);

INSERT INTO schema_migrations(version) VALUES(3);
