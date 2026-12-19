-- Serialize bootstrap across app instances, including the first CREATE TABLE.
SELECT pg_advisory_xact_lock(hashtext('seats.bootstrap'));

CREATE TABLE IF NOT EXISTS events (
    id text PRIMARY KEY,
    title text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 100),
    starts_at timestamptz NOT NULL,
    capacity integer NOT NULL CHECK (capacity BETWEEN 1 AND 1000)
);

CREATE TABLE IF NOT EXISTS registrations (
    id bigint GENERATED ALWAYS AS IDENTITY (CACHE 1) PRIMARY KEY,
    event_id text NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 60),
    email_hash bytea NOT NULL CHECK (octet_length(email_hash) = 32),
    owner_hash bytea NOT NULL CHECK (octet_length(owner_hash) = 32),
    UNIQUE (event_id, email_hash)
);

CREATE INDEX IF NOT EXISTS registrations_roster ON registrations (event_id, id);

-- Only an event inserted by this transaction gets guests. Restarts never refill it.
WITH demo AS (
    INSERT INTO events (id, title, starts_at, capacity)
    VALUES ('demo', 'Sunday Sketch Club',
            (date_trunc('week', CURRENT_TIMESTAMP AT TIME ZONE 'UTC')
             + interval '27 days 14 hours') AT TIME ZONE 'UTC', 6)
    ON CONFLICT (id) DO NOTHING
    RETURNING id
)
INSERT INTO registrations (event_id, name, email_hash, owner_hash)
SELECT demo.id, guest.name, sha256(gen_random_uuid()::text::bytea), sha256(gen_random_uuid()::text::bytea)
FROM demo CROSS JOIN unnest(ARRAY['Maya Patel', 'Leo Chen', 'Anna Brooks', 'Noah Kim', 'Eva Lin'])
    WITH ORDINALITY AS guest(name, ordinal)
ORDER BY guest.ordinal;
