-- Page changes: a release that adds, renames, moves or removes a page of the
-- app shows it on Next release, and the team's page approvers give an OK.
ALTER TABLE team_releases ADD COLUMN page_file TEXT NOT NULL DEFAULT '';        -- the menu's source file in the repository ('' = not tracked)
ALTER TABLE team_releases ADD COLUMN page_approvers TEXT NOT NULL DEFAULT '[]'; -- user ids who may tick "Page OK" ([] = the team's admins)

-- An OK is for one exact change (print = what the page was and became): when
-- the page changes again before the release, it needs a new one. closed_at =
-- the change is gone from the next release (it went live, or was taken back).
CREATE TABLE page_oks (
  team_id   INTEGER NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
  repo      TEXT NOT NULL,
  print     TEXT NOT NULL,
  label     TEXT NOT NULL DEFAULT '',
  ok_by     INTEGER REFERENCES users(id) ON DELETE SET NULL,
  ok_at     TEXT NOT NULL,
  closed_at TEXT,
  PRIMARY KEY (team_id, repo, print)
);
