-- Releases: what happens to an issue after "Done". A release published on
-- GitHub (a production push) marks every issue it carries as released; a
-- tester ticks "Tested"; the people who talk to users tick "Users told" once
-- both are there. Issues also say who asked for them (a client or internal).

-- A team's release tracking (off until an admin switches it on).
CREATE TABLE team_releases (
  team_id          INTEGER PRIMARY KEY REFERENCES teams(id) ON DELETE CASCADE,
  enabled          INTEGER NOT NULL DEFAULT 0,
  repo             TEXT NOT NULL DEFAULT '',   -- owner/name whose releases count ('' = any repository sending them)
  slack_channel_id INTEGER,                    -- team_slack channel the release message goes to (NULL = none)
  announcers       TEXT NOT NULL DEFAULT '[]', -- user ids who may tick "Users told" ([] = the team's admins)
  since            TEXT NOT NULL DEFAULT '',   -- tracking start: issues done before it are not listed as waiting
  updated_at       TEXT NOT NULL
);

-- One push to production (a published release, e.g. v3.17.1).
CREATE TABLE releases (
  id              INTEGER PRIMARY KEY,
  team_id         INTEGER NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
  repo            TEXT NOT NULL,
  version         TEXT NOT NULL,
  url             TEXT NOT NULL DEFAULT '',
  published_at    TEXT NOT NULL,
  imported        INTEGER NOT NULL DEFAULT 0, -- read from GitHub's past releases, not announced in Slack
  note            TEXT NOT NULL DEFAULT '',   -- why no issues could be found, when that happened
  slack_posted_at TEXT,
  slack_error     TEXT NOT NULL DEFAULT '',
  created_at      TEXT NOT NULL,
  UNIQUE (team_id, repo, version)
);
CREATE INDEX releases_team ON releases(team_id, published_at);

-- The clients a team's issues can be requested by.
CREATE TABLE team_clients (
  id         INTEGER PRIMARY KEY,
  team_id    INTEGER NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
  name       TEXT NOT NULL COLLATE NOCASE,
  created_at TEXT NOT NULL,
  UNIQUE (team_id, name)
);

-- An issue's way out: tested, released, users told, and who asked for it.
CREATE TABLE issue_ship (
  issue_id       INTEGER PRIMARY KEY REFERENCES issues(id) ON DELETE CASCADE,
  tested_at      TEXT,
  tested_by      INTEGER,
  release_id     INTEGER REFERENCES releases(id) ON DELETE SET NULL,
  told_at        TEXT,
  told_by        INTEGER,                  -- NULL with told_at = told before tracking started
  requested      TEXT NOT NULL DEFAULT '' CHECK (requested IN ('', 'client', 'internal')),
  client_id      INTEGER REFERENCES team_clients(id) ON DELETE SET NULL,
  requested_user TEXT NOT NULL DEFAULT '',
  updated_at     TEXT NOT NULL
);
CREATE INDEX issue_ship_release ON issue_ship(release_id);
