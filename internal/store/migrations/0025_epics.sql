-- Epics: an issue that holds other issues of its team (Area → Epic → Issue →
-- sub-issue). is_epic marks one; epic_id puts an issue into one.
ALTER TABLE issues ADD COLUMN is_epic INTEGER NOT NULL DEFAULT 0;
ALTER TABLE issues ADD COLUMN epic_id INTEGER REFERENCES issues(id) ON DELETE SET NULL;
CREATE INDEX idx_issues_epic ON issues(epic_id) WHERE epic_id IS NOT NULL;
CREATE INDEX idx_issues_is_epic ON issues(team_id) WHERE is_epic = 1;
