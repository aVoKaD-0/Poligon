ALTER TABLE users ADD COLUMN password_digest bytea;
ALTER TABLE users ADD CONSTRAINT password_account_digest CHECK (
    (issuer = 'platform-password') = (password_digest IS NOT NULL)
    AND (password_digest IS NULL OR octet_length(password_digest) = 49)
);
INSERT INTO schema_migrations(version) VALUES(2);
