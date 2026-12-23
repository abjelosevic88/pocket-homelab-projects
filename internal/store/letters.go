package store

// Ticket letters: an epic, or a project within a team, can have its own short
// letters that stand in front of its issues' numbers instead of the team key
// ("CH-1185" for the Checkout epic, not "WEB-1185"). The number stays the
// team's, so an issue keeps it wherever it moves inside the team.
//
// Letters belong to exactly one team, like a second key of that team: any of
// a team's letters (also ones no longer in use) plus a number opens the
// team's issue with that number.

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"strings"
)

// LettersRe is what ticket letters may look like: 2 to 5 letters or digits,
// starting with a letter.
var LettersRe = regexp.MustCompile(`^[A-Z][A-Z0-9]{1,4}$`)

// TicketLetters are letters of a team and what they stand for now (neither
// an epic nor a project: no longer in use).
type TicketLetters struct {
	Letters   string `json:"letters"`
	TeamID    int64  `json:"team_id"`
	EpicID    *int64 `json:"epic_id,omitempty"`
	ProjectID *int64 `json:"project_id,omitempty"`
}

// LettersTakenError says who has the letters someone asked for.
type LettersTakenError struct {
	Letters string
	TeamKey bool          // they are a team's key
	Other   bool          // another team's letters
	By      TicketLetters // the epic or project of the same team
}

func (e *LettersTakenError) Error() string { return "the letters " + e.Letters + " are taken" }

// epicOfSQL is the epic issue i counts under for its letters: itself when it
// is an epic, its own epic, else the epic of the issue it is a sub-issue of
// (and of that one's parent).
func epicOfSQL(i string) string {
	return `CASE WHEN ` + i + `.is_epic = 1 THEN ` + i + `.id ELSE COALESCE(` + i + `.epic_id,
		(SELECT COALESCE(lp.epic_id, (SELECT lg.epic_id FROM issues lg WHERE lg.id = lp.parent_id)) FROM issues lp WHERE lp.id = ` + i + `.parent_id)) END`
}

// PrefixSQL is what stands in front of the number of issue i (its team is
// t): the letters of its epic, else of its project in this team, else the
// team key. Only a live epic of the same team counts, as in epicJoin.
func PrefixSQL(i, t string) string {
	return `COALESCE(
		(SELECT tl.letters FROM ticket_letters tl JOIN issues le ON le.id = tl.epic_id
			WHERE tl.epic_id = ` + epicOfSQL(i) + ` AND tl.team_id = ` + i + `.team_id
				AND le.team_id = ` + i + `.team_id AND le.is_epic = 1 AND le.deleted_at IS NULL),
		(SELECT tl.letters FROM ticket_letters tl WHERE tl.project_id = ` + i + `.project_id AND tl.team_id = ` + i + `.team_id),
		` + t + `.key)`
}

// identSQL is the identifier of issue i of team t.
func identSQL(i, t string) string { return PrefixSQL(i, t) + ` || '-' || ` + i + `.number` }

// IdentSQL is identSQL for the server's own queries.
func IdentSQL(i, t string) string { return identSQL(i, t) }

func scanLetters(rows *sql.Rows) ([]TicketLetters, error) {
	defer rows.Close()
	out := []TicketLetters{}
	for rows.Next() {
		var l TicketLetters
		var epic, project sql.NullInt64
		if err := rows.Scan(&l.Letters, &l.TeamID, &epic, &project); err != nil {
			return nil, err
		}
		l.EpicID, l.ProjectID = nullI64(epic), nullI64(project)
		out = append(out, l)
	}
	return out, rows.Err()
}

// lettersCols reads letters with what they stand for now: an epic that was
// trashed, stopped being an epic or left the team no longer holds them.
const lettersCols = `tl.letters, tl.team_id,
	(SELECT le.id FROM issues le WHERE le.id = tl.epic_id AND le.team_id = tl.team_id AND le.is_epic = 1 AND le.deleted_at IS NULL),
	(SELECT p.id FROM projects p WHERE p.id = tl.project_id AND p.deleted_at IS NULL)`

// TeamLetters lists a team's letters, the ones in use first.
func (s *Store) TeamLetters(ctx context.Context, teamID int64) ([]TicketLetters, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+lettersCols+` FROM ticket_letters tl WHERE tl.team_id = ? ORDER BY tl.letters`, teamID)
	if err != nil {
		return nil, err
	}
	return scanLetters(rows)
}

// LettersOf lists the letters of several teams.
func (s *Store) LettersOf(ctx context.Context, teamIDs []int64) ([]TicketLetters, error) {
	if len(teamIDs) == 0 {
		return []TicketLetters{}, nil
	}
	q, args := inInts(teamIDs)
	rows, err := s.DB.QueryContext(ctx, `SELECT `+lettersCols+` FROM ticket_letters tl WHERE tl.team_id IN (`+q+`) ORDER BY tl.letters`, args...)
	if err != nil {
		return nil, err
	}
	return scanLetters(rows)
}

// TeamPrefixes is everything an identifier of the team's issues can start
// with: its key and all its letters, upper case.
func (s *Store) TeamPrefixes(ctx context.Context, t *Team) []string {
	out := []string{strings.ToUpper(t.Key)}
	list, _ := s.TeamLetters(ctx, t.ID)
	for _, l := range list {
		out = append(out, l.Letters)
	}
	return out
}

// LettersInUse reports whether the letters are a team's key or any team's letters.
func (s *Store) LettersInUse(ctx context.Context, letters string) bool {
	letters = strings.ToUpper(strings.TrimSpace(letters))
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT (SELECT COUNT(1) FROM teams WHERE key = ?1) + (SELECT COUNT(1) FROM ticket_letters WHERE letters = ?1)`, letters).Scan(&n)
	return n > 0
}

// lettersFree reports whether the team may give the letters to an epic or a
// project: nobody else's, and not standing for something of its own already.
func lettersFree(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, teamID int64, letters string) error {
	var n int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(1) FROM teams WHERE key = ?`, letters).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return &LettersTakenError{Letters: letters, TeamKey: true}
	}
	var l TicketLetters
	var epic, project sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT `+lettersCols+` FROM ticket_letters tl WHERE tl.letters = ?`, letters).Scan(&l.Letters, &l.TeamID, &epic, &project)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	l.EpicID, l.ProjectID = nullI64(epic), nullI64(project)
	if l.TeamID != teamID {
		return &LettersTakenError{Letters: letters, Other: true}
	}
	if l.EpicID != nil || l.ProjectID != nil {
		return &LettersTakenError{Letters: letters, By: l}
	}
	return nil
}

// LettersFree reports whether the team may give the letters to the epic (or
// the project): nil, or a *LettersTakenError. Its own letters are free to it.
func (s *Store) LettersFree(ctx context.Context, teamID int64, epicID, projectID *int64, letters string) error {
	letters = strings.ToUpper(strings.TrimSpace(letters))
	if !LettersRe.MatchString(letters) {
		return errors.New("letters are 2 to 5 letters or digits and start with a letter")
	}
	err := lettersFree(ctx, s.DB, teamID, letters)
	var taken *LettersTakenError
	if errors.As(err, &taken) && !taken.TeamKey && !taken.Other {
		if epicID != nil && taken.By.EpicID != nil && *taken.By.EpicID == *epicID || projectID != nil && taken.By.ProjectID != nil && *taken.By.ProjectID == *projectID {
			return nil
		}
	}
	return err
}

// SetEpicLetters gives an epic its letters; "" takes them away (they stay
// the team's and keep opening the old identifiers).
func (s *Store) SetEpicLetters(ctx context.Context, teamID, epicID int64, letters string) error {
	return s.setLetters(ctx, teamID, &epicID, nil, letters)
}

// SetProjectLetters gives a project its letters within one team.
func (s *Store) SetProjectLetters(ctx context.Context, teamID, projectID int64, letters string) error {
	return s.setLetters(ctx, teamID, nil, &projectID, letters)
}

func (s *Store) setLetters(ctx context.Context, teamID int64, epicID, projectID *int64, letters string) error {
	letters = strings.ToUpper(strings.TrimSpace(letters))
	if letters != "" && !LettersRe.MatchString(letters) {
		return errors.New("letters are 2 to 5 letters or digits and start with a letter")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := rememberIdents(ctx, tx, `i.team_id = ?`, teamID); err != nil {
		return err
	}
	// let go of what it had
	if epicID != nil {
		_, err = tx.ExecContext(ctx, `UPDATE ticket_letters SET epic_id = NULL WHERE epic_id = ?`, *epicID)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE ticket_letters SET project_id = NULL WHERE project_id = ? AND team_id = ?`, *projectID, teamID)
	}
	if err != nil {
		return err
	}
	if letters != "" {
		if err := lettersFree(ctx, tx, teamID, letters); err != nil {
			return err
		}
		// (letters whose epic or project is gone are taken over)
		if _, err := tx.ExecContext(ctx, `INSERT INTO ticket_letters (letters, team_id, epic_id, project_id, created_at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT (letters) DO UPDATE SET epic_id = excluded.epic_id, project_id = excluded.project_id`,
			letters, teamID, ptrArg(epicID), ptrArg(projectID), Now()); err != nil {
			return conflict(err)
		}
	}
	if err := reindexIdents(ctx, tx, `SELECT id FROM issues WHERE team_id = ?`, teamID); err != nil {
		return err
	}
	return tx.Commit()
}

// reindexIdents writes the current identifiers of the issues `which` selects
// into the search index.
func reindexIdents(ctx context.Context, tx *sql.Tx, which string, args ...any) error {
	_, err := tx.ExecContext(ctx, `UPDATE issues_fts SET ident = (SELECT `+identSQL("i", "t")+` FROM issues i JOIN teams t ON t.id = i.team_id WHERE i.id = issues_fts.rowid)
		WHERE rowid IN (`+which+`) AND rowid IN (SELECT id FROM issues)`, args...)
	return err
}

// ReindexIdentifiers refreshes the identifiers of a team's issues in the
// search index (its key or letters changed).
func (s *Store) ReindexIdentifiers(ctx context.Context, teamID int64) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	if err := reindexIdents(ctx, tx, `SELECT id FROM issues WHERE team_id = ?`, teamID); err != nil {
		return err
	}
	return tx.Commit()
}

// IssueIdentifier is the identifier an issue has now.
func (s *Store) IssueIdentifier(ctx context.Context, id int64) string {
	var ident string
	_ = s.DB.QueryRowContext(ctx, `SELECT `+identSQL("i", "t")+` FROM issues i JOIN teams t ON t.id = i.team_id WHERE i.id = ?`, id).Scan(&ident)
	return ident
}

// ErrKeyIsLetters: a team can't take a key that is an epic's or a project's
// letters (they open that team's issues).
var ErrKeyIsLetters = errors.New("an epic or a project already has those letters; choose another key")

func (s *Store) keyIsLetters(ctx context.Context, key string) bool {
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM ticket_letters WHERE letters = ?`, key).Scan(&n)
	return n > 0
}

// rememberIdents keeps what the issues `where` selects (alias i) read now as
// former identifiers, before their letters change. The key and number always
// open an issue, so only identifiers with letters need keeping.
func rememberIdents(ctx context.Context, tx *sql.Tx, where string, args ...any) error {
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO issue_aliases (identifier, issue_id)
		SELECT `+identSQL("i", "t")+`, i.id FROM issues i JOIN teams t ON t.id = i.team_id
		WHERE `+where+` AND `+PrefixSQL("i", "t")+` <> t.key`, args...)
	return err
}

// IssueIDInText resolves an identifier someone or something wrote in free
// text (a branch name, a commit, a pull request's title). There letters
// count only for an issue that goes or went by them: "demo-2" in a branch
// is not issue 2 of the team that has an epic with the letters DEMO. The
// team's key and former identifiers count as always.
func (s *Store) IssueIDInText(ctx context.Context, ident string) (int64, error) {
	id, err := s.IssueIDByIdentifier(ctx, ident)
	if err != nil {
		return 0, err
	}
	written := strings.ToUpper(strings.TrimSpace(ident))
	var n int
	err = s.DB.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(1) FROM issues i JOIN teams t ON t.id = i.team_id WHERE i.id = ?1 AND (t.key || '-' || i.number = ?2 OR `+identSQL("i", "t")+` = ?2))
		+ (SELECT COUNT(1) FROM issue_aliases WHERE identifier = ?2 AND issue_id = ?1)`, id, written).Scan(&n)
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, ErrNotFound
	}
	return id, nil
}
