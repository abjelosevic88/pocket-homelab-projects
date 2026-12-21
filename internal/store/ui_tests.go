package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"strings"
)

// UITest is one UI test of an issue's branch: Pocket AI ran it on the team's
// test machine (deploy_id is the run there); the row is made when the run
// starts and filled in when it finishes.
type UITest struct {
	ID         int64   `json:"id"`
	IssueID    int64   `json:"issue_id"`
	DeployID   int64   `json:"deploy_id"`
	Branch     string  `json:"branch"`
	SHA        string  `json:"sha"`
	StartedBy  *int64  `json:"started_by"`
	StartedAt  string  `json:"started_at"`
	FinishedAt *string `json:"finished_at"`
	Status     string  `json:"status"` // running | ok | failed
	// Outcome: passed | look (passed, but a person should look) | failed |
	// skipped (nothing was run); "" from an older Pocket AI (Status says it).
	Outcome   string          `json:"outcome"`
	Label     string          `json:"label"`
	Reason    string          `json:"reason"`
	Result    json.RawMessage `json:"result"` // what Pocket AI found, null when it said nothing
	URL       string          `json:"url"`    // the report on the test machine
	Auto      bool            `json:"auto"`   // started by itself
	CommentID *int64          `json:"comment_id"`
}

// Verdict is the outcome, worked out from the status for a run of an older
// Pocket AI ("" while it runs).
func (t *UITest) Verdict() string {
	switch {
	case t.Outcome != "":
		return t.Outcome
	case t.Status == "ok":
		return "passed"
	case t.Status == "failed":
		return "failed"
	}
	return ""
}

const uiTestCols = `id, issue_id, deploy_id, branch, sha, started_by, started_at, finished_at, status, outcome, label, reason, result, url, auto, comment_id`

func scanUITest(row interface{ Scan(...any) error }) (*UITest, error) {
	var t UITest
	var by, comment sql.NullInt64
	var finished sql.NullString
	var result string
	if err := row.Scan(&t.ID, &t.IssueID, &t.DeployID, &t.Branch, &t.SHA, &by, &t.StartedAt, &finished, &t.Status, &t.Outcome, &t.Label, &t.Reason, &result, &t.URL, &t.Auto, &comment); err != nil {
		return nil, notFound(err)
	}
	t.StartedBy, t.CommentID, t.FinishedAt = nullI64(by), nullI64(comment), nullStr(finished)
	if result != "" && json.Valid([]byte(result)) {
		t.Result = json.RawMessage(result)
	}
	return &t, nil
}

func (s *Store) uiTestsWhere(ctx context.Context, where string, args ...any) ([]UITest, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+uiTestCols+` FROM ui_tests `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UITest{}
	for rows.Next() {
		t, err := scanUITest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// AddUITest records a started run (once per issue and run: a second call
// returns the row that is there).
func (s *Store) AddUITest(ctx context.Context, t *UITest) (*UITest, error) {
	if t.StartedAt == "" {
		t.StartedAt = Now()
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO ui_tests (issue_id, deploy_id, branch, sha, started_by, started_at, auto) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		t.IssueID, t.DeployID, t.Branch, t.SHA, ptrArg(t.StartedBy), t.StartedAt, boolInt(t.Auto)); err != nil {
		return nil, err
	}
	return s.UITestOfDeploy(ctx, t.IssueID, t.DeployID)
}

// GetUITest loads one run.
func (s *Store) GetUITest(ctx context.Context, id int64) (*UITest, error) {
	return scanUITest(s.DB.QueryRowContext(ctx, `SELECT `+uiTestCols+` FROM ui_tests WHERE id = ?`, id))
}

// UITestOfDeploy is the issue's run with that id in Pocket AI.
func (s *Store) UITestOfDeploy(ctx context.Context, issueID, deployID int64) (*UITest, error) {
	return scanUITest(s.DB.QueryRowContext(ctx, `SELECT `+uiTestCols+` FROM ui_tests WHERE issue_id = ? AND deploy_id = ?`, issueID, deployID))
}

// IssueUITests lists an issue's runs, newest first.
func (s *Store) IssueUITests(ctx context.Context, issueID int64, limit int) ([]UITest, error) {
	if limit <= 0 {
		limit = 10
	}
	return s.uiTestsWhere(ctx, `WHERE issue_id = ? ORDER BY id DESC LIMIT ?`, issueID, limit)
}

// OpenUITests lists the runs that have not finished yet (all issues).
func (s *Store) OpenUITests(ctx context.Context) ([]UITest, error) {
	return s.uiTestsWhere(ctx, `WHERE finished_at IS NULL ORDER BY id`)
}

// FinishUITest fills a run in when it finished. Only the first call does it
// (true): whoever gets true writes the Activity entry and the comment.
func (s *Store) FinishUITest(ctx context.Context, t *UITest) (bool, error) {
	finished := Now()
	if t.FinishedAt != nil && *t.FinishedAt != "" {
		finished = *t.FinishedAt
	}
	res, err := s.DB.ExecContext(ctx, `UPDATE ui_tests SET finished_at = ?, status = ?, outcome = ?, label = ?, reason = ?, result = ?, url = ?,
		sha = CASE WHEN ? != '' THEN ? ELSE sha END WHERE id = ? AND finished_at IS NULL`,
		finished, t.Status, t.Outcome, t.Label, t.Reason, string(t.Result), t.URL, t.SHA, t.SHA, t.ID)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		t.FinishedAt = &finished
	}
	return n > 0, nil
}

// SetUITestComment remembers the comment that carries a run's result.
func (s *Store) SetUITestComment(ctx context.Context, id, commentID int64) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE ui_tests SET comment_id = ? WHERE id = ?`, commentID, id)
	return err
}

// LatestUITests is the newest finished run of each issue (without the result's details).
func (s *Store) LatestUITests(ctx context.Context, issueIDs []int64) (map[int64]*UITest, error) {
	out := map[int64]*UITest{}
	for len(issueIDs) > 0 {
		n := min(len(issueIDs), 500)
		q, args := inInts(issueIDs[:n])
		issueIDs = issueIDs[n:]
		list, err := s.uiTestsWhere(ctx, `WHERE id IN (SELECT MAX(id) FROM ui_tests WHERE finished_at IS NOT NULL AND issue_id IN (`+q+`) GROUP BY issue_id)`, args...)
		if err != nil {
			return nil, err
		}
		for i := range list {
			list[i].Result = nil
			out[list[i].IssueID] = &list[i]
		}
	}
	return out, nil
}

// TeamHasUITests: a UI test of one of the team's issues was run at least once.
func (s *Store) TeamHasUITests(ctx context.Context, teamID int64) bool {
	var n int
	_ = s.DB.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM ui_tests u JOIN issues i ON i.id = u.issue_id WHERE i.team_id = ?)`, teamID).Scan(&n)
	return n > 0
}

// UITestCounts adds up the newest UI test of each done issue of an epic.
type UITestCounts struct {
	Passed int `json:"passed"`
	Look   int `json:"look"`
	Failed int `json:"failed"`
	NotRun int `json:"not_run"` // never tested, or the last run ran nothing
}

// EpicUITestCounts counts, for each epic, its done issues by their newest finished UI test.
func (s *Store) EpicUITestCounts(ctx context.Context, epicIDs []int64) (map[int64]UITestCounts, error) {
	out := map[int64]UITestCounts{}
	if len(epicIDs) == 0 {
		return out, nil
	}
	q, args := inInts(epicIDs)
	rows, err := s.DB.QueryContext(ctx, `SELECT c.epic_id, COALESCE(u.outcome, ''), COALESCE(u.status, ''), COUNT(1)
		FROM issues c JOIN issues e ON e.id = c.epic_id AND e.team_id = c.team_id
		JOIN workflow_states cs ON cs.id = c.state_id
		LEFT JOIN ui_tests u ON u.id = (SELECT MAX(x.id) FROM ui_tests x WHERE x.issue_id = c.id AND x.finished_at IS NOT NULL)
		WHERE c.epic_id IN (`+q+`) AND c.deleted_at IS NULL AND cs.type = 'completed' GROUP BY 1, 2, 3`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var epic int64
		var n int
		t := UITest{}
		if err := rows.Scan(&epic, &t.Outcome, &t.Status, &n); err != nil {
			return nil, err
		}
		c := out[epic]
		switch t.Verdict() {
		case "passed":
			c.Passed += n
		case "look":
			c.Look += n
		case "failed":
			c.Failed += n
		default:
			c.NotRun += n
		}
		out[epic] = c
	}
	return out, rows.Err()
}

// ---------- the team's choices ----------

// TeamUITests is what a team chose for its UI tests.
type TeamUITests struct {
	Comment bool   `json:"comment"` // the result as a comment on the issue
	Auto    bool   `json:"auto"`    // run it by itself when a pull request gets new commits
	AutoBy  *int64 `json:"auto_by"` // who switched that on: the runs are theirs
}

// GetTeamUITests returns the team's choices (the defaults when never saved).
func (s *Store) GetTeamUITests(ctx context.Context, teamID int64) TeamUITests {
	t := TeamUITests{Comment: true}
	var by sql.NullInt64
	if err := s.DB.QueryRowContext(ctx, `SELECT comment, auto, auto_by FROM team_ui_tests WHERE team_id = ?`, teamID).Scan(&t.Comment, &t.Auto, &by); err != nil {
		return TeamUITests{Comment: true}
	}
	t.AutoBy = nullI64(by)
	return t
}

// SaveTeamUITests stores the team's choices.
func (s *Store) SaveTeamUITests(ctx context.Context, teamID int64, t TeamUITests) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO team_ui_tests (team_id, comment, auto, auto_by, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(team_id) DO UPDATE SET comment = excluded.comment, auto = excluded.auto, auto_by = excluded.auto_by, updated_at = excluded.updated_at`,
		teamID, boolInt(t.Comment), boolInt(t.Auto), ptrArg(t.AutoBy), Now())
	return err
}

// ---------- UI tests that start by themselves ----------

// SameCommit: two commit ids name the same commit (one may be the short form).
func SameCommit(a, b string) bool {
	a, b = strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
	if len(a) < 7 || len(b) < 7 {
		return false
	}
	return strings.HasPrefix(a, b) || strings.HasPrefix(b, a)
}

// ---------- signing ----------

// SigningSecret is a random secret of this box for signing links (made on
// first use; kept sealed in the settings like the other secrets).
func (s *Store) SigningSecret(ctx context.Context, name string) ([]byte, error) {
	key := "secret." + name
	if v := s.unseal(s.BoxSetting(ctx, key)); v != "" {
		if b, err := hex.DecodeString(v); err == nil && len(b) >= 32 {
			return b, nil
		}
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	if err := s.SetBoxSetting(ctx, key, s.seal(hex.EncodeToString(b))); err != nil {
		return nil, err
	}
	return b, nil
}
