-- Ticket letters: an epic, or a project within a team, can have its own short
-- letters that stand in front of its issues' numbers instead of the team key
-- ("CH-1185" for the Checkout epic, not "WEB-1185"). The number stays the
-- team's, so an issue keeps it wherever it moves inside the team.
--
-- Letters belong to exactly one team, like a second key: "CH-1185" is issue
-- 1185 of the team that owns CH. A row whose epic and project are both empty
-- is letters no longer in use: they still open the old identifiers and the
-- team can give them to another epic or project.
CREATE TABLE ticket_letters (
  letters    TEXT PRIMARY KEY,
  team_id    INTEGER NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
  epic_id    INTEGER REFERENCES issues(id) ON DELETE SET NULL,
  project_id INTEGER REFERENCES projects(id) ON DELETE SET NULL,
  created_at TEXT NOT NULL
);
CREATE UNIQUE INDEX ticket_letters_epic ON ticket_letters(epic_id) WHERE epic_id IS NOT NULL;
CREATE UNIQUE INDEX ticket_letters_project ON ticket_letters(team_id, project_id) WHERE project_id IS NOT NULL;
CREATE INDEX ticket_letters_team ON ticket_letters(team_id);
