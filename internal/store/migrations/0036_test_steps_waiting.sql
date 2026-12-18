-- A writing that stands still: Pocket AI asked for an OK in its conversation
-- and waits for a person. The issue says so, with the way to that conversation.
ALTER TABLE test_steps ADD COLUMN waiting_since TEXT;
ALTER TABLE test_steps ADD COLUMN thread_url TEXT NOT NULL DEFAULT '';
