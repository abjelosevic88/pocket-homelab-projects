-- How to test an issue (test_steps.go): the steps a user tester follows, in
-- plain words. Pocket AI writes them from the issue and its pull requests (a
-- row is made when it starts; state says how that goes), or a person writes
-- or corrects them by hand.
CREATE TABLE test_steps (
  issue_id   INTEGER PRIMARY KEY REFERENCES issues(id) ON DELETE CASCADE,
  body       TEXT NOT NULL DEFAULT '',     -- Markdown; '' = none written yet
  source     TEXT NOT NULL DEFAULT '',     -- who wrote the text as it is: ai | person
  written_at TEXT,
  written_by INTEGER REFERENCES users(id) ON DELETE SET NULL, -- who asked for it, or who edited it
  state      TEXT NOT NULL DEFAULT '',     -- '' | writing | failed
  error      TEXT NOT NULL DEFAULT '',     -- why the last try failed
  draft_id   TEXT NOT NULL DEFAULT '',     -- the conversation in Pocket AI that writes them
  run_as     INTEGER REFERENCES users(id) ON DELETE SET NULL, -- whose Pocket AI writes them
  asked_by   INTEGER REFERENCES users(id) ON DELETE SET NULL,
  started_at TEXT,
  auto       INTEGER NOT NULL DEFAULT 0,   -- started by itself (the issue went to the testers)
  tries      INTEGER NOT NULL DEFAULT 0,   -- tries that started by themselves
  note       TEXT NOT NULL DEFAULT ''      -- what the person asked to mind
);
CREATE INDEX test_steps_writing ON test_steps(state) WHERE state = 'writing';

-- A team's choices: Pocket AI writes the steps by itself when an issue goes to
-- the user testers (off by default; it runs as the person who switched it on,
-- also for teammates without a Pocket AI of their own), and what every test
-- needs to know (where the app is, which account to use).
CREATE TABLE team_test_steps (
  team_id    INTEGER PRIMARY KEY REFERENCES teams(id) ON DELETE CASCADE,
  auto       INTEGER NOT NULL DEFAULT 0,
  auto_by    INTEGER REFERENCES users(id) ON DELETE SET NULL,
  guide      TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL DEFAULT ''
);
