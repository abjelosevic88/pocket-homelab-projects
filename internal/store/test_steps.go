package store

import (
	"context"
	"database/sql"
	"strings"
)

// TestSteps is how to test an issue: the steps a user tester follows, in
// plain words. Pocket AI writes them (State says how that goes) or a person
// does; Body is what is shown.
type TestSteps struct {
	IssueID   int64   `json:"issue_id"`
	Body      string  `json:"body"`       // Markdown, "" = none written yet
	Source    string  `json:"source"`     // ai | person ("" = none yet)
	WrittenAt *string `json:"written_at"` // when the text as it is was written
	WrittenBy *int64  `json:"written_by"` // who asked Pocket AI for it, or who wrote it by hand
	State     string  `json:"state"`      // "" | writing | failed
	Error     string  `json:"error"`
	StartedAt *string `json:"started_at"`
	Auto      bool    `json:"auto"`
	AskedBy   *int64  `json:"asked_by"`
	Note      string  `json:"note"`
	// WaitingSince: Pocket AI asked for an OK in its conversation and waits
	// for a person since then. URL: that conversation (given to the person
	// whose Pocket AI it is only).
	WaitingSince *string `json:"waiting_since"`
	URL          string  `json:"url,omitempty"`

	DraftID string `json:"-"`
	RunAs   *int64 `json:"-"`
	Tries   int    `json:"-"`
}

const testStepsCols = `issue_id, body, source, written_at, written_by, state, error, draft_id, run_as, asked_by, started_at, auto, tries, note, waiting_since, thread_url`

func scanTestSteps(row interface{ Scan(...any) error }) (*TestSteps, error) {
	var t TestSteps
	var by, runAs, asked sql.NullInt64
	var written, started, waiting sql.NullString
	if err := row.Scan(&t.IssueID, &t.Body, &t.Source, &written, &by, &t.State, &t.Error, &t.DraftID, &runAs, &asked, &started, &t.Auto, &t.Tries, &t.Note, &waiting, &t.URL); err != nil {
		return nil, notFound(err)
	}
	t.WrittenAt, t.WrittenBy, t.RunAs, t.AskedBy, t.StartedAt = nullStr(written), nullI64(by), nullI64(runAs), nullI64(asked), nullStr(started)
	t.WaitingSince = nullStr(waiting)
	return &t, nil
}

// GetTestSteps returns an issue's test steps (ErrNotFound when it has none
// and nobody asked for them yet).
func (s *Store) GetTestSteps(ctx context.Context, issueID int64) (*TestSteps, error) {
	return scanTestSteps(s.DB.QueryRowContext(ctx, `SELECT `+testStepsCols+` FROM test_steps WHERE issue_id = ?`, issueID))
}

// WriteTestSteps saves steps a person wrote or corrected; an empty body takes
// them away (and with them what is left of an earlier try).
func (s *Store) WriteTestSteps(ctx context.Context, issueID, by int64, body string) error {
	if strings.TrimSpace(body) == "" {
		_, err := s.DB.ExecContext(ctx, `DELETE FROM test_steps WHERE issue_id = ?`, issueID)
		return err
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO test_steps (issue_id, body, source, written_at, written_by) VALUES (?, ?, 'person', ?, ?)
		ON CONFLICT(issue_id) DO UPDATE SET body = excluded.body, source = 'person', written_at = excluded.written_at, written_by = excluded.written_by,
		state = CASE WHEN state = 'failed' THEN '' ELSE state END, error = ''`, issueID, body, Now(), by)
	return err
}

// StartTestSteps notes that Pocket AI began writing an issue's steps (the
// text there stays until the new one is in). False when a writing is already
// under way.
func (s *Store) StartTestSteps(ctx context.Context, t *TestSteps) (bool, error) {
	tries := 0
	if t.Auto {
		tries = 1
	}
	res, err := s.DB.ExecContext(ctx, `INSERT INTO test_steps (issue_id, state, draft_id, run_as, asked_by, started_at, auto, tries, note) VALUES (?, 'writing', ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(issue_id) DO UPDATE SET state = 'writing', error = '', draft_id = excluded.draft_id, run_as = excluded.run_as, asked_by = excluded.asked_by,
		started_at = excluded.started_at, auto = excluded.auto, tries = tries + excluded.tries, note = excluded.note,
		waiting_since = NULL, thread_url = ''
		WHERE test_steps.state != 'writing'`,
		t.IssueID, t.DraftID, ptrArg(t.RunAs), ptrArg(t.AskedBy), Now(), boolInt(t.Auto), tries, t.Note)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// FinishTestSteps saves what Pocket AI wrote for the writing that draft
// started. False when that writing is no longer the one under way (stopped,
// or a newer one took its place).
func (s *Store) FinishTestSteps(ctx context.Context, issueID int64, draftID, body string) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE test_steps SET body = ?, source = 'ai', written_at = ?, written_by = asked_by, state = '', error = '', waiting_since = NULL
		WHERE issue_id = ? AND state = 'writing' AND draft_id = ?`, body, Now(), issueID, draftID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// FailTestSteps ends a writing without steps (the text from before stays).
// draftID "" fails whatever writing is under way.
func (s *Store) FailTestSteps(ctx context.Context, issueID int64, draftID, why string) (bool, error) {
	res, err := s.DB.ExecContext(ctx, `UPDATE test_steps SET state = 'failed', error = ?, waiting_since = NULL WHERE issue_id = ? AND state = 'writing' AND (? = '' OR draft_id = ?)`,
		why, issueID, draftID, draftID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// SetTestStepsWaiting notes whether the writing that draft started stands
// still, waiting for a person's OK in its conversation (url: where that is).
func (s *Store) SetTestStepsWaiting(ctx context.Context, issueID int64, draftID string, waiting bool, url string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE test_steps SET waiting_since = CASE WHEN ? THEN COALESCE(waiting_since, ?) ELSE NULL END,
		thread_url = CASE WHEN ? != '' THEN ? ELSE thread_url END WHERE issue_id = ? AND state = 'writing' AND draft_id = ?`,
		boolInt(waiting), Now(), url, url, issueID, draftID)
	return err
}

// NoteTestStepsFailure records a try that never started (Pocket AI could not
// be reached): the text from before stays, the error shows.
func (s *Store) NoteTestStepsFailure(ctx context.Context, issueID int64, asked *int64, auto bool, why string) error {
	tries := 0
	if auto {
		tries = 1
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO test_steps (issue_id, state, error, asked_by, started_at, auto, tries) VALUES (?, 'failed', ?, ?, ?, ?, ?)
		ON CONFLICT(issue_id) DO UPDATE SET state = 'failed', error = excluded.error, asked_by = excluded.asked_by, started_at = excluded.started_at,
		auto = excluded.auto, tries = tries + excluded.tries WHERE test_steps.state != 'writing'`, issueID, why, ptrArg(asked), Now(), boolInt(auto), tries)
	return err
}

// WritingTestSteps lists the writings under way (all issues).
func (s *Store) WritingTestSteps(ctx context.Context) ([]TestSteps, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+testStepsCols+` FROM test_steps WHERE state = 'writing' ORDER BY started_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TestSteps{}
	for rows.Next() {
		t, err := scanTestSteps(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// TestStepsBrief says where the steps of some issues stand: "ready" (there is
// a text), "writing" or "failed"; issues nobody asked for are left out. With
// a text, a new writing or a failed one still counts as ready.
type TestStepsBrief struct {
	State     string // ready | writing | failed
	Writing   bool   // Pocket AI is at it right now (a first text or a new one)
	Tries     int
	StartedAt string
}

// TestStepsOf returns where the steps of the given issues stand.
func (s *Store) TestStepsOf(ctx context.Context, issueIDs []int64) (map[int64]TestStepsBrief, error) {
	out := map[int64]TestStepsBrief{}
	for len(issueIDs) > 0 {
		n := min(len(issueIDs), 500)
		args := make([]any, n)
		for i, id := range issueIDs[:n] {
			args[i] = id
		}
		issueIDs = issueIDs[n:]
		rows, err := s.DB.QueryContext(ctx, `SELECT issue_id, body != '', state, tries, COALESCE(started_at, '') FROM test_steps WHERE issue_id IN (?`+strings.Repeat(",?", n-1)+`)`, args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var has bool
			var state string
			b := TestStepsBrief{}
			if err := rows.Scan(&id, &has, &state, &b.Tries, &b.StartedAt); err != nil {
				rows.Close()
				return nil, err
			}
			b.Writing = state == "writing"
			switch {
			case has:
				b.State = "ready"
			case state == "writing" || state == "failed":
				b.State = state
			default:
				continue
			}
			out[id] = b
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ---------- the team's choices ----------

// TeamTestSteps is what a team chose for its test steps.
type TeamTestSteps struct {
	Auto   bool   `json:"auto"`    // Pocket AI writes them when an issue goes to the user testers
	AutoBy *int64 `json:"auto_by"` // who switched that on: the writing runs as them
	Guide  string `json:"guide"`   // what every test needs to know: where the app is, which account
}

// GetTeamTestSteps returns the team's choices (the defaults when never saved).
func (s *Store) GetTeamTestSteps(ctx context.Context, teamID int64) TeamTestSteps {
	var t TeamTestSteps
	var by sql.NullInt64
	if err := s.DB.QueryRowContext(ctx, `SELECT auto, auto_by, guide FROM team_test_steps WHERE team_id = ?`, teamID).Scan(&t.Auto, &by, &t.Guide); err != nil {
		return TeamTestSteps{}
	}
	t.AutoBy = nullI64(by)
	return t
}

// SaveTeamTestSteps stores the team's choices.
func (s *Store) SaveTeamTestSteps(ctx context.Context, teamID int64, t TeamTestSteps) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO team_test_steps (team_id, auto, auto_by, guide, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(team_id) DO UPDATE SET auto = excluded.auto, auto_by = excluded.auto_by, guide = excluded.guide, updated_at = excluded.updated_at`,
		teamID, boolInt(t.Auto), ptrArg(t.AutoBy), t.Guide, Now())
	return err
}

// TeamsWritingTestSteps lists the teams whose test steps are written by themselves.
func (s *Store) TeamsWritingTestSteps(ctx context.Context) ([]int64, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT team_id FROM team_test_steps WHERE auto = 1 AND auto_by IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// SetTestStepsDraft notes the conversation in Pocket AI that writes an
// issue's steps (the writing was claimed with StartTestSteps before).
func (s *Store) SetTestStepsDraft(ctx context.Context, issueID int64, draftID string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE test_steps SET draft_id = ? WHERE issue_id = ? AND state = 'writing'`, draftID, issueID)
	return err
}

// TeamTestStepsWriting counts the team's writings under way.
func (s *Store) TeamTestStepsWriting(ctx context.Context, teamID int64) int {
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM test_steps ts JOIN issues i ON i.id = ts.issue_id WHERE i.team_id = ? AND ts.state = 'writing'`, teamID).Scan(&n)
	return n
}
