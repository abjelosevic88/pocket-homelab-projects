-- Releases, part 4: user testing and feature flags.
--
-- User tested: a second tick, by the team's user testers (e.g. the people who
-- talk to users), after the engineer's "Tested". When a team has user testers,
-- an issue is ready to announce only once both are ticked. The testers get a
-- reminder the day before the testing days run out (test_reminded_at).
ALTER TABLE issue_ship ADD COLUMN user_tested_at TEXT;
ALTER TABLE issue_ship ADD COLUMN user_tested_by INTEGER;
ALTER TABLE issue_ship ADD COLUMN test_reminded_at TEXT;
-- The feature flag an issue sits behind: '' = found by itself (from its pull
-- requests, its issue or its epic), 'set' = the flag in `flag`, 'none' = no flag.
ALTER TABLE issue_ship ADD COLUMN flag_mode TEXT NOT NULL DEFAULT '' CHECK (flag_mode IN ('', 'set', 'none'));
ALTER TABLE issue_ship ADD COLUMN flag TEXT NOT NULL DEFAULT '';

ALTER TABLE team_releases ADD COLUMN testers TEXT NOT NULL DEFAULT '[]';       -- user ids who tick "User tested" ([] = no user testing)
ALTER TABLE team_releases ADD COLUMN test_days INTEGER NOT NULL DEFAULT 7;     -- days users have to test after the engineer did
ALTER TABLE team_releases ADD COLUMN flag_envs TEXT NOT NULL DEFAULT '[]';     -- where flags are read: [{name, ref, files, prod}]

-- Each feature flag's value per environment, as last read from the
-- repository's env files. changed_at = when the value last changed there
-- (the commit that set it, or when a later read saw it change).
CREATE TABLE feature_flags (
  team_id    INTEGER NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
  env        TEXT NOT NULL,
  name       TEXT NOT NULL,
  value      INTEGER,               -- 1 on, 0 off, NULL = not set there
  file       TEXT NOT NULL DEFAULT '',
  changed_at TEXT,
  seen_at    TEXT NOT NULL,
  PRIMARY KEY (team_id, env, name)
);

-- When each environment was last read (and what went wrong).
CREATE TABLE feature_flag_reads (
  team_id INTEGER NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
  env     TEXT NOT NULL,
  ref     TEXT NOT NULL DEFAULT '',
  read_at TEXT NOT NULL,
  error   TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (team_id, env)
);

-- The upper-case names a merged pull request adds or changes (to find the
-- flag an issue sits behind): tokens = {NAME: lines}, env = names it sets in
-- an env file.
CREATE TABLE pr_flags (
  team_id INTEGER NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
  repo    TEXT NOT NULL,
  number  INTEGER NOT NULL,
  tokens  TEXT NOT NULL DEFAULT '{}',
  env     TEXT NOT NULL DEFAULT '[]',
  read_at TEXT NOT NULL,
  error   TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (team_id, repo, number)
);
