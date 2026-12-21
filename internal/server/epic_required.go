package server

// An epic is planned in full (ATH-976): it has a project (when its team has
// any open project), a lead who owns it, "Done when", a start date and a
// target launch date. A new epic needs all of them, an issue becomes an
// epic only with all of them, and a change can't take one away from an
// epic. An older epic that misses some stays editable; its plan says what
// is missing (epicView.Missing).

import (
	"context"
	"slices"
	"strings"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// The fields an epic needs, in the words the person reads.
const (
	needProject  = "a project"
	needLead     = "a lead (who owns it)"
	needDoneWhen = "Done when"
	needStart    = "a start date"
	needLaunch   = "a target launch date"
)

// teamHasOpenProjects: an epic of a team without open projects can't be
// given one, so it isn't asked for.
func (s *Server) teamHasOpenProjects(ctx context.Context, teamID int64) bool {
	var n int
	_ = s.store.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM projects p JOIN project_teams pt ON pt.project_id = p.id
		WHERE pt.team_id = ? AND p.deleted_at IS NULL AND p.status NOT IN ('completed', 'canceled')`, teamID).Scan(&n)
	return n > 0
}

// epicMissing lists what an epic with this project, lead and plan lacks.
// hasProjects reports whether the team has open projects (asked only when
// the project is empty).
func epicMissing(projectID, leadID *int64, p store.EpicPlan, hasProjects func() bool) []string {
	var out []string
	if projectID == nil && hasProjects() {
		out = append(out, needProject)
	}
	if leadID == nil {
		out = append(out, needLead)
	}
	if strings.TrimSpace(p.DoneWhen) == "" {
		out = append(out, needDoneWhen)
	}
	if strings.TrimSpace(p.StartDate) == "" {
		out = append(out, needStart)
	}
	if strings.TrimSpace(p.LaunchDate) == "" {
		out = append(out, needLaunch)
	}
	return out
}

// planAfter is the plan once the change is applied.
func planAfter(p store.EpicPlan, in planInput) store.EpicPlan {
	if in.StartDate != nil {
		p.StartDate = strings.TrimSpace(*in.StartDate)
	}
	if in.LaunchDate != nil {
		p.LaunchDate = strings.TrimSpace(*in.LaunchDate)
	}
	if in.DoneWhen != nil {
		p.DoneWhen = strings.TrimSpace(*in.DoneWhen)
	}
	return p
}

// checkNewEpic: a new epic comes with everything it needs.
func (s *Server) checkNewEpic(ctx context.Context, is *store.Issue, in planInput) error {
	if !is.IsEpic {
		return nil
	}
	p := planAfter(store.EpicPlan{}, in)
	missing := epicMissing(is.ProjectID, is.AssigneeID, p, func() bool { return s.teamHasOpenProjects(ctx, is.TeamID) })
	if len(missing) > 0 {
		return badRequest("An epic needs a project, a lead, Done when, a start date and a target launch date. Still missing: " + joinAnd(missing) + ".")
	}
	if p.LaunchDate < p.StartDate { // checked here too: the plan is saved after the epic
		return badRequest("the target launch date is before the start date")
	}
	return nil
}

// checkEpicChange: an issue becomes an epic only with everything an epic
// needs, and a change to an epic can't empty what it has. before is the
// issue as stored, after the issue with the change applied (not saved yet).
func (s *Server) checkEpicChange(ctx context.Context, before, after *store.Issue, in planInput) error {
	if !after.IsEpic {
		return nil
	}
	p, err := s.store.EpicPlanOf(ctx, before.ID)
	if err != nil {
		return err
	}
	hasProjects := func() bool { return s.teamHasOpenProjects(ctx, after.TeamID) }
	now := epicMissing(after.ProjectID, after.AssigneeID, planAfter(*p, in), hasProjects)
	if !before.IsEpic {
		if len(now) > 0 {
			return badRequest("To make " + before.Identifier + " an epic, give it " + joinAnd(now) + " too: every epic has a project, a lead, Done when, a start date and a target launch date.")
		}
		return nil
	}
	was := epicMissing(before.ProjectID, before.AssigneeID, *p, func() bool { return s.teamHasOpenProjects(ctx, before.TeamID) })
	var lost []string
	for _, m := range now {
		if !slices.Contains(was, m) {
			lost = append(lost, m)
		}
	}
	if len(lost) > 0 {
		return badRequest(before.Identifier + " is an epic: it can't be without " + joinAnd(lost) + ".")
	}
	return nil
}
