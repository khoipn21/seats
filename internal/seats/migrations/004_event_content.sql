-- Keep the canonical document bytes so equivalent edits can be compared directly.
ALTER TABLE events
    ADD COLUMN IF NOT EXISTS description json,
    ADD COLUMN IF NOT EXISTS thumbnail text NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS local_thumbnails (
    key text PRIMARY KEY,
    data bytea NOT NULL
);

-- The grace period outlasts an upload request. Attaching a thumbnail consumes
-- its pending row in the same transaction that writes the event.
CREATE TABLE IF NOT EXISTS thumbnail_cleanup (
    key text PRIMARY KEY,
    retry_at timestamptz NOT NULL DEFAULT now() + interval '10 minutes'
);
