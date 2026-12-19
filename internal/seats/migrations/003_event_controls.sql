-- Historical links stay public. Only the trusted owner command assigns the demo.
ALTER TABLE events
    ADD COLUMN IF NOT EXISTS organizer_id bigint REFERENCES organizers(id),
    ADD COLUMN IF NOT EXISTS status text NOT NULL DEFAULT 'open'
        CHECK (status IN ('open', 'paused', 'canceled')),
    ADD COLUMN IF NOT EXISTS revision bigint NOT NULL DEFAULT 1 CHECK (revision > 0),
    ADD COLUMN IF NOT EXISTS version bigint NOT NULL DEFAULT 1 CHECK (version > 0);

CREATE INDEX IF NOT EXISTS events_organizer ON events (organizer_id, starts_at, id);
