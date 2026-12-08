-- A sticky note on an issue: a line or two only its writer sees ("waiting on
-- Ognjen's review", "step 3 of 5 done"), shown on top of the issue and on its
-- tab so switching between issues tells you where each one stands.
CREATE TABLE issue_stickies (
  issue_id   INTEGER NOT NULL REFERENCES issues(id) ON DELETE CASCADE,
  user_id    INTEGER NOT NULL,
  body       TEXT NOT NULL,
  color      TEXT NOT NULL DEFAULT 'yellow',
  updated_at TEXT NOT NULL,
  PRIMARY KEY (issue_id, user_id)
);
