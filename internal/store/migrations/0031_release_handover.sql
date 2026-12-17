-- Hand over to user testing: an issue (or a whole epic, its issues with it)
-- goes to the user testers before or without the engineer's test.
ALTER TABLE issue_ship ADD COLUMN handed_over_at TEXT;
ALTER TABLE issue_ship ADD COLUMN handed_over_by INTEGER REFERENCES users(id) ON DELETE SET NULL;
-- Engineer tested ticked by the pull requests' checks ('checks'), and when they were last read.
ALTER TABLE issue_ship ADD COLUMN tested_ci TEXT NOT NULL DEFAULT '';
ALTER TABLE issue_ship ADD COLUMN ci_read_at TEXT;
-- The team's choices: tick Engineer tested when the checks pass; e-mail the testers' daily list.
ALTER TABLE team_releases ADD COLUMN auto_tested INTEGER NOT NULL DEFAULT 0;
ALTER TABLE team_releases ADD COLUMN test_email INTEGER NOT NULL DEFAULT 1;
