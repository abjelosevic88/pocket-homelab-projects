-- Releases, part 2: the pull requests of each release (also those that belong
-- to no issue, so they can be linked or ignored), what is on the development
-- branch for the next release, and issues that need no release (non-code work).
CREATE TABLE release_prs (
  team_id    INTEGER NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
  repo       TEXT NOT NULL,
  number     INTEGER NOT NULL,
  release_id INTEGER REFERENCES releases(id) ON DELETE SET NULL, -- NULL = not released yet (an ignore mark only)
  title      TEXT NOT NULL DEFAULT '',
  branch     TEXT NOT NULL DEFAULT '',
  ignored    INTEGER NOT NULL DEFAULT 0, -- "not for users": kept out of the lists of PRs without an issue
  created_at TEXT NOT NULL,
  PRIMARY KEY (team_id, repo, number)
);
CREATE INDEX release_prs_release ON release_prs(release_id);

ALTER TABLE issue_ship ADD COLUMN no_release INTEGER NOT NULL DEFAULT 0;
ALTER TABLE team_releases ADD COLUMN branch TEXT NOT NULL DEFAULT '';        -- development branch ('' = the repository's default)
ALTER TABLE team_releases ADD COLUMN skip_labels TEXT NOT NULL DEFAULT '[]'; -- label ids whose issues need no release
