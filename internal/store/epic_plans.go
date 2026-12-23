package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
)

// SignOff is who signed a step of an epic's testing flow off, and when.
type SignOff struct {
	At string `json:"at"`
	By *int64 `json:"by"`
}

// EpicSteps are the sign-offs of the testing flow, in order.
var EpicSteps = []string{"build", "ai_testing", "handover", "user_testing", "launch"}

// epicStepCols maps a step to its columns in epic_plans.
var epicStepCols = map[string][2]string{
	"build":        {"built_at", "built_by"},
	"ai_testing":   {"ai_tested_at", "ai_tested_by"},
	"handover":     {"handed_over_at", "handed_over_by"},
	"user_testing": {"user_tested_at", "user_tested_by"},
	"launch":       {"launched_at", "launched_by"},
}

// EpicPlan is an epic's roadmap plan: its dates, its "Done when" and the
// sign-offs given so far (keyed by step).
type EpicPlan struct {
	IssueID        int64               `json:"-"`
	StartDate      string              `json:"start_date"`
	LaunchDate     string              `json:"launch_date"`
	DoneWhen       string              `json:"done_when"`
	SignOffs       map[string]*SignOff `json:"sign_offs"`
	TestRemindedAt *string             `json:"-"`
	// NoUserTesting: this epic goes without user testing (no handover call,
	// no user testers): Launch follows AI testing.
	NoUserTesting bool `json:"-"`
}

// Steps are the sign-offs this epic goes through, in order.
func (p *EpicPlan) Steps() []string {
	if !p.NoUserTesting {
		return EpicSteps
	}
	return []string{"build", "ai_testing", "launch"}
}

const planCols = `p.start_date, p.launch_date, p.done_when, p.built_at, p.built_by, p.ai_tested_at, p.ai_tested_by,
	p.handed_over_at, p.handed_over_by, p.user_tested_at, p.user_tested_by, p.launched_at, p.launched_by, p.test_reminded_at,
	sh.handed_over_at, sh.handed_over_by, COALESCE(p.no_user_testing, 0)`

// planJoins: an epic's plan and its Releases row (the hand-over to the user
// testers is one fact for both pages: given on either, it counts on both).
const planJoins = ` LEFT JOIN epic_plans p ON p.issue_id = i.id LEFT JOIN issue_ship sh ON sh.issue_id = i.id`

// planScan reads planCols; a missing plan (LEFT JOIN) reads as an empty one.
type planScan struct {
	start, launch, done sql.NullString
	at                  [5]sql.NullString
	by                  [5]sql.NullInt64
	reminded            sql.NullString
	shipAt              sql.NullString
	shipBy              sql.NullInt64
	noUser              bool
}

func (p *planScan) dest() []any {
	return []any{&p.start, &p.launch, &p.done, &p.at[0], &p.by[0], &p.at[1], &p.by[1], &p.at[2], &p.by[2], &p.at[3], &p.by[3], &p.at[4], &p.by[4], &p.reminded, &p.shipAt, &p.shipBy, &p.noUser}
}

func (p *planScan) plan(id int64) *EpicPlan {
	out := &EpicPlan{IssueID: id, StartDate: p.start.String, LaunchDate: p.launch.String, DoneWhen: p.done.String, SignOffs: map[string]*SignOff{}, NoUserTesting: p.noUser}
	for i, step := range EpicSteps {
		if p.at[i].Valid && p.at[i].String != "" {
			out.SignOffs[step] = &SignOff{At: p.at[i].String, By: nullI64(p.by[i])}
		}
	}
	if p.reminded.Valid {
		out.TestRemindedAt = &p.reminded.String
	}
	if out.SignOffs["handover"] == nil && !out.NoUserTesting && p.shipAt.Valid && p.shipAt.String != "" { // handed over on the Releases page
		out.SignOffs["handover"] = &SignOff{At: p.shipAt.String, By: nullI64(p.shipBy)}
	}
	return out
}

// EpicPlanOf is an epic's plan (an empty one when nothing was planned yet).
func (s *Store) EpicPlanOf(ctx context.Context, issueID int64) (*EpicPlan, error) {
	var p planScan
	err := s.DB.QueryRowContext(ctx, `SELECT `+planCols+` FROM issues i`+planJoins+` WHERE i.id = ?`, issueID).Scan(p.dest()...)
	if errors.Is(err, sql.ErrNoRows) {
		return &EpicPlan{IssueID: issueID, SignOffs: map[string]*SignOff{}}, nil
	}
	if err != nil {
		return nil, err
	}
	return p.plan(issueID), nil
}

// SaveEpicPlan writes an epic's dates and "Done when".
func (s *Store) SaveEpicPlan(ctx context.Context, p *EpicPlan) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO epic_plans (issue_id, start_date, launch_date, done_when, updated_at) VALUES (?,?,?,?,?)
		ON CONFLICT(issue_id) DO UPDATE SET start_date = excluded.start_date, launch_date = excluded.launch_date, done_when = excluded.done_when, updated_at = excluded.updated_at`,
		p.IssueID, p.StartDate, p.LaunchDate, p.DoneWhen, Now())
	return err
}

// SetEpicUserTesting turns an epic's user testing on or off.
func (s *Store) SetEpicUserTesting(ctx context.Context, issueID int64, on bool) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO epic_plans (issue_id, no_user_testing, updated_at) VALUES (?,?,?)
		ON CONFLICT(issue_id) DO UPDATE SET no_user_testing = excluded.no_user_testing, updated_at = excluded.updated_at`, issueID, !on, Now())
	return err
}

// SetEpicSignOff signs a step off (by may be nil for the box) or, with
// on false, takes the sign-off back.
func (s *Store) SetEpicSignOff(ctx context.Context, issueID int64, step string, on bool, by *int64) error {
	cols, ok := epicStepCols[step]
	if !ok {
		return errors.New("unknown step " + step)
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO epic_plans (issue_id, updated_at) VALUES (?, ?)`, issueID, Now()); err != nil {
		return err
	}
	var at any
	var who any
	if on {
		at, who = Now(), ptrArg(by)
	}
	extra := ""
	if step == "handover" { // a new handover starts a new testing window
		extra = ", test_reminded_at = NULL"
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE epic_plans SET `+cols[0]+` = ?, `+cols[1]+` = ?, updated_at = ?`+extra+` WHERE issue_id = ?`, at, who, Now(), issueID)
	return err
}

// MarkEpicTestReminded records the testers' reminder (true when this call did it).
func (s *Store) MarkEpicTestReminded(ctx context.Context, issueID int64) bool {
	res, err := s.DB.ExecContext(ctx, `UPDATE epic_plans SET test_reminded_at = ? WHERE issue_id = ? AND test_reminded_at IS NULL`, Now(), issueID)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}

// RoadmapEpic is an epic as the Roadmap shows it: the issue's essentials,
// its plan and its tickets counted by state.
type RoadmapEpic struct {
	ID         int64     `json:"id"`
	Identifier string    `json:"identifier"`
	Title      string    `json:"title"`
	TeamID     int64     `json:"team_id"`
	ProjectID  *int64    `json:"project_id"`
	AssigneeID *int64    `json:"assignee_id"`
	StateID    int64     `json:"state_id"`
	StateType  string    `json:"state_type"`
	Open       int       `json:"open"`
	InProgress int       `json:"in_progress"`
	Done       int       `json:"done"`
	Plan       *EpicPlan `json:"-"`
}

// RoadmapEpics lists the live, unarchived, not canceled epics of the teams
// (one epic when only > 0) with their plans and ticket counts.
func (s *Store) RoadmapEpics(ctx context.Context, teamIDs []int64, only int64) ([]*RoadmapEpic, error) {
	out := []*RoadmapEpic{}
	if len(teamIDs) == 0 {
		return out, nil
	}
	q, args := inInts(teamIDs)
	cond := ""
	if only > 0 {
		cond = ` AND i.id = ` + strconv.FormatInt(only, 10)
	} else {
		cond = ` AND i.archived_at IS NULL AND ws.type != 'canceled'`
	}
	count := func(types string) string {
		return `(SELECT COUNT(1) FROM issues c JOIN workflow_states cs ON cs.id = c.state_id WHERE c.epic_id = i.id AND c.team_id = i.team_id AND c.deleted_at IS NULL AND cs.type IN (` + types + `))`
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT i.id, `+PrefixSQL("i", "t")+`, i.number, i.title, i.team_id, i.project_id, i.assignee_id, i.state_id, ws.type,
		`+count(`'triage','backlog','unstarted'`)+`, `+count(`'started'`)+`, `+count(`'completed','canceled'`)+`, `+planCols+`
		FROM issues i JOIN teams t ON t.id = i.team_id JOIN workflow_states ws ON ws.id = i.state_id`+planJoins+`
		WHERE i.is_epic = 1 AND i.deleted_at IS NULL AND t.archived_at IS NULL AND i.team_id IN (`+q+`)`+cond+` ORDER BY t.key, i.number`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e RoadmapEpic
		var key string
		var num int64
		var project, assignee sql.NullInt64
		var p planScan
		dest := append([]any{&e.ID, &key, &num, &e.Title, &e.TeamID, &project, &assignee, &e.StateID, &e.StateType, &e.Open, &e.InProgress, &e.Done}, p.dest()...)
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		e.Identifier = key + "-" + strconv.FormatInt(num, 10)
		e.ProjectID, e.AssigneeID = nullI64(project), nullI64(assignee)
		e.Plan = p.plan(e.ID)
		out = append(out, &e)
	}
	return out, rows.Err()
}

// SetShipHandover hands an epic (or issue) over to the user testers on the
// Releases page too, or takes that back.
func (s *Store) SetShipHandover(ctx context.Context, issueID int64, on bool, by *int64) error {
	if !on {
		_, err := s.DB.ExecContext(ctx, `UPDATE issue_ship SET handed_over_at = NULL, handed_over_by = NULL,
			test_reminded_at = CASE WHEN tested_at IS NULL THEN NULL ELSE test_reminded_at END, updated_at = ? WHERE issue_id = ? AND handed_over_at IS NOT NULL`, Now(), issueID)
		return err
	}
	if _, err := s.DB.ExecContext(ctx, `INSERT OR IGNORE INTO issue_ship (issue_id, updated_at) VALUES (?, ?)`, issueID, Now()); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE issue_ship SET handed_over_at = ?, handed_over_by = ?, updated_at = ? WHERE issue_id = ? AND handed_over_at IS NULL`, Now(), ptrArg(by), Now(), issueID)
	return err
}
