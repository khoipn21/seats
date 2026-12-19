-- Only seed the demo's visibility when adding the column. A later restart
-- must not publish it again after the organizer makes it link-only.
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_attribute
        WHERE attrelid = 'events'::regclass AND attname = 'listed' AND NOT attisdropped
    ) THEN
        ALTER TABLE events ADD COLUMN listed boolean NOT NULL DEFAULT false;
        UPDATE events SET listed = true WHERE id = 'demo';
    END IF;
END $$;

CREATE INDEX IF NOT EXISTS events_directory ON events (starts_at, id)
    WHERE listed AND status = 'open';
