-- UI tests of an issue's branch (deploy.go, ui_tests.go). Pocket AI runs the
-- test on the team's test machine; a row is made when a run starts and filled
-- in when it finishes: the outcome (passed | look = passed but a person should
-- look | failed | skipped = nothing was run; '' from an older Pocket AI, where
-- status says it), a short label and reason, and the whole result as JSON.
CREATE TABLE ui_tests (
  id          INTEGER PRIMARY KEY,
  issue_id    INTEGER NOT NULL REFERENCES issues(id) ON DELETE CASCADE,
  deploy_id   INTEGER NOT NULL,              -- the run in Pocket AI
  branch      TEXT NOT NULL DEFAULT '',
  sha         TEXT NOT NULL DEFAULT '',
  started_by  INTEGER REFERENCES users(id) ON DELETE SET NULL,
  started_at  TEXT NOT NULL,
  finished_at TEXT,
  status      TEXT NOT NULL DEFAULT 'running', -- running | ok | failed
  outcome     TEXT NOT NULL DEFAULT '',
  label       TEXT NOT NULL DEFAULT '',
  reason      TEXT NOT NULL DEFAULT '',
  result      TEXT NOT NULL DEFAULT '',        -- JSON, '' = none
  url         TEXT NOT NULL DEFAULT '',        -- the report on the test machine
  auto        INTEGER NOT NULL DEFAULT 0,      -- started by itself (a pull request got new commits)
  comment_id  INTEGER REFERENCES comments(id) ON DELETE SET NULL,
  UNIQUE (issue_id, deploy_id)
);
CREATE INDEX ui_tests_issue ON ui_tests(issue_id, id);
CREATE INDEX ui_tests_open ON ui_tests(finished_at) WHERE finished_at IS NULL;

-- A team's choices for UI tests: the result as a comment on the issue (on by
-- default), and running the test by itself when a pull request gets new
-- commits (off by default; it runs as the person who switched it on).
CREATE TABLE team_ui_tests (
  team_id    INTEGER PRIMARY KEY REFERENCES teams(id) ON DELETE CASCADE,
  comment    INTEGER NOT NULL DEFAULT 1,
  auto       INTEGER NOT NULL DEFAULT 0,
  auto_by    INTEGER REFERENCES users(id) ON DELETE SET NULL,
  updated_at TEXT NOT NULL DEFAULT ''
);

-- UI tests waiting to start by themselves. One waiting row per issue and
-- branch: a newer push replaces it and the wait (10 quiet minutes) starts
-- again. Rows stay after they started or were dropped, so the same commit is
-- never queued twice.
CREATE TABLE ui_test_queue (
  id        INTEGER PRIMARY KEY,
  issue_id  INTEGER NOT NULL REFERENCES issues(id) ON DELETE CASCADE,
  branch    TEXT NOT NULL,
  sha       TEXT NOT NULL DEFAULT '',
  user_id   INTEGER REFERENCES users(id) ON DELETE CASCADE,
  pushed_at TEXT NOT NULL,                    -- the last push: quiet since then
  state     TEXT NOT NULL DEFAULT 'queued',   -- queued | started | dropped
  note      TEXT NOT NULL DEFAULT '',         -- why it was dropped
  tries     INTEGER NOT NULL DEFAULT 0,
  deploy_id INTEGER,
  done_at   TEXT
);
CREATE UNIQUE INDEX ui_test_queue_waiting ON ui_test_queue(issue_id, branch) WHERE state = 'queued';
CREATE INDEX ui_test_queue_sha ON ui_test_queue(issue_id, sha);
