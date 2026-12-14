-- Releases, part 3.
-- read_all: the release's commits were read to the end. Releases recorded
-- before this stopped after 1000 commits, so a big release missed the pull
-- requests merged late in it; they are read again once (0 = read again).
-- auto_told: its issues counted as "users told" when it was recorded (Read
-- past releases with "already told"), so issues found in it later count too.
ALTER TABLE releases ADD COLUMN read_all INTEGER NOT NULL DEFAULT 0;
ALTER TABLE releases ADD COLUMN auto_told INTEGER NOT NULL DEFAULT 0;

UPDATE releases SET auto_told = 1
WHERE imported = 1 AND EXISTS (
  SELECT 1 FROM issue_ship sh JOIN issues i ON i.id = sh.issue_id
  JOIN releases r2 ON r2.team_id = i.team_id AND r2.imported = 1 AND r2.published_at = sh.told_at
  WHERE i.team_id = releases.team_id AND sh.told_by IS NULL);

-- An automatic "users told" (no person ticked it) belongs to the release it
-- came with: an issue that moved on to a newer release with more work in it
-- was not announced for that one.
UPDATE issue_ship SET told_at = NULL
WHERE told_by IS NULL AND told_at IS NOT NULL AND release_id IS NOT NULL
  AND told_at < (SELECT published_at FROM releases WHERE id = issue_ship.release_id);
