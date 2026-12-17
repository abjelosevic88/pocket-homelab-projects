-- What a pull request's description says about its feature flag: a line
-- "Feature flag: NAME" ('NAME') or "Feature flag: none" ('-'); '' = nothing said.
-- body_read = 0: the description wasn't read yet (rows read before this).
ALTER TABLE pr_flags ADD COLUMN declared TEXT NOT NULL DEFAULT '';
ALTER TABLE pr_flags ADD COLUMN body_read INTEGER NOT NULL DEFAULT 0;
