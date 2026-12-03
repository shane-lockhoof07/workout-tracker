-- Sign-in: passwords, roles, sessions and an audit log.
--
-- users.role was set at seeding and read by nothing. It becomes the account's
-- role: 'admin' (users, AI settings, the schedule) or 'member'. Existing rows
-- keep what they had; anything else becomes 'member'.
--
-- A user with no password cannot sign in until one is set (the set-password
-- command, or an admin).
ALTER TABLE users ADD COLUMN IF NOT EXISTS password_hash TEXT NOT NULL DEFAULT '';
ALTER TABLE users ADD COLUMN IF NOT EXISTS is_active BOOLEAN NOT NULL DEFAULT TRUE;
ALTER TABLE users ADD COLUMN IF NOT EXISTS last_login_at TIMESTAMPTZ;
UPDATE users SET role = 'member' WHERE role IS DISTINCT FROM 'admin';
ALTER TABLE users ALTER COLUMN role SET DEFAULT 'member';
ALTER TABLE users ALTER COLUMN role SET NOT NULL;
ALTER TABLE users ADD CONSTRAINT users_role_check CHECK (role IN ('admin', 'member'));

-- Server-side sessions: the cookie holds a random token, this table only its
-- SHA-256, so a copy of the database cannot be replayed as a session.
CREATE TABLE sessions (
    id           TEXT PRIMARY KEY,
    user_id      INT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at   TIMESTAMPTZ NOT NULL,
    expires_at   TIMESTAMPTZ NOT NULL,
    last_seen_at TIMESTAMPTZ NOT NULL,
    user_agent   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX sessions_user ON sessions (user_id);

-- Append-only: the app only ever inserts here.
CREATE TABLE audit_log (
    id          BIGSERIAL PRIMARY KEY,
    at          TIMESTAMPTZ NOT NULL,
    actor_id    INT,
    action      TEXT NOT NULL,
    target_type TEXT NOT NULL DEFAULT '',
    target_id   TEXT NOT NULL DEFAULT '',
    ip          TEXT NOT NULL DEFAULT '',
    detail      JSONB
);
CREATE INDEX audit_log_at ON audit_log (at DESC);
