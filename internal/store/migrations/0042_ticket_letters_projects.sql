-- Ticket letters are a project's only: epics end and issues move between
-- them, so letters per epic made identifiers change too often and nobody
-- could tell whether letters meant a project or an epic. An issue reads by
-- the project it is in (within its team), else by the team key.
CREATE TABLE ticket_letters_new (
  letters    TEXT PRIMARY KEY,
  team_id    INTEGER NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
  project_id INTEGER REFERENCES projects(id) ON DELETE SET NULL,
  created_at TEXT NOT NULL
);
-- (an epic's letters stay the team's, no longer in use: they keep opening the old identifiers)
INSERT INTO ticket_letters_new (letters, team_id, project_id, created_at) SELECT letters, team_id, project_id, created_at FROM ticket_letters;
DROP TABLE ticket_letters;
ALTER TABLE ticket_letters_new RENAME TO ticket_letters;
CREATE UNIQUE INDEX ticket_letters_project ON ticket_letters(team_id, project_id) WHERE project_id IS NOT NULL;
CREATE INDEX ticket_letters_team ON ticket_letters(team_id);
