CREATE TABLE IF NOT EXISTS organizers (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    username text COLLATE "C" NOT NULL UNIQUE CHECK (username ~ '^[a-z0-9_-]{3,32}$'),
    password_hash bytea NOT NULL,
    role text NOT NULL CHECK (role IN ('owner', 'organizer')),
    revoked_at timestamptz,
    CHECK (role <> 'owner' OR revoked_at IS NULL)
);

-- Even two concurrent bootstrap commands can create only one owner.
CREATE UNIQUE INDEX IF NOT EXISTS organizers_single_owner ON organizers (role) WHERE role = 'owner';

CREATE TABLE IF NOT EXISTS organizer_sessions (
    token_hash bytea PRIMARY KEY CHECK (octet_length(token_hash) = 32),
    organizer_id bigint NOT NULL REFERENCES organizers(id),
    expires_at timestamptz NOT NULL
);

CREATE INDEX IF NOT EXISTS organizer_sessions_account ON organizer_sessions (organizer_id);
CREATE INDEX IF NOT EXISTS organizer_sessions_expiry ON organizer_sessions (expires_at);

CREATE TABLE IF NOT EXISTS invitations (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    label text NOT NULL CHECK (char_length(label) BETWEEN 1 AND 60),
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    expires_at timestamptz NOT NULL DEFAULT (clock_timestamp() + interval '168 hours'),
    organizer_id bigint UNIQUE REFERENCES organizers(id),
    revoked_at timestamptz
);
