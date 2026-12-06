-- Explain: the person's private note in Pocket Notes that keeps the
-- conversation's answer ("" = not saved yet).
ALTER TABLE issue_threads ADD COLUMN note_url TEXT NOT NULL DEFAULT '';
ALTER TABLE remote_threads ADD COLUMN note_url TEXT NOT NULL DEFAULT '';
