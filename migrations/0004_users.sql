CREATE TABLE users (
    id            INTEGER PRIMARY KEY,
    username      TEXT NOT NULL UNIQUE COLLATE NOCASE,
    -- Set for accounts that log in through OIDC: the provider's subject.
    oidc_sub      TEXT UNIQUE,
    -- bcrypt; empty for accounts with no local password.
    password_hash TEXT NOT NULL DEFAULT '',
    admin         INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL
) STRICT;

CREATE TABLE sessions (
    -- SHA-256 of the cookie value, so a leaked DB opens no session.
    token_hash TEXT PRIMARY KEY,
    user_id    INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL
) STRICT;

-- NULL for rooms made before accounts existed; the first account created takes them.
ALTER TABLE rooms ADD COLUMN owner_id INTEGER REFERENCES users (id);

CREATE INDEX rooms_owner ON rooms (owner_id);
