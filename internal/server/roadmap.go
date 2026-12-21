package server

// The Roadmap plans epics (ATH-942): each epic has a start date, a target
// launch date and "Done when", and moves through the testing flow agreed for
// every feature by sign-offs: Build → AI testing → Handover (the call) → User
// testing (the team's user testers, 7 days by default) → Launched. The target
// handover is worked back from the launch: launch − the testing days.

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

func (s *Server) roadmapRoutes(r chi.Router) {
	r.Get("/roadmap", s.handleRoadmap)
	r.Put("/issues/{ref}/plan", s.handleEpicPlan)
}

// planInput is what changes an epic's plan (also part of issueInput, so the
// AI tools' create/update issue can plan an epic).
type planInput struct {
	StartDate   *string `json:"start_date"`
	LaunchDate  *string `json:"launch_date"`
	DoneWhen    *string `json:"done_when"`
	SignOff     string  `json:"sign_off"`      // the next step to sign off (build, ai_testing, handover, user_testing, launch)
	UndoSignOff string  `json:"undo_sign_off"` // the last signed step to take back
	// UserTesting false: the epic goes without user testing (no handover
	// call, no user testers); Launch follows AI testing (ATH-975).
	UserTesting *bool `json:"user_testing"`
}

func (p planInput) any() bool {
	return p.StartDate != nil || p.LaunchDate != nil || p.DoneWhen != nil || p.SignOff != "" || p.UndoSignOff != "" || p.UserTesting != nil
}

var stepLabel = map[string]string{"build": "Build", "ai_testing": "AI testing", "handover": "Handover", "user_testing": "User testing", "launch": "Launch"}

// epicView is an epic with everything worked out from its plan.
type epicView struct {
	*store.RoadmapEpic
	StartDate    string                    `json:"start_date"`
	LaunchDate   string                    `json:"launch_date"`
	HandoverDate string                    `json:"handover_date"` // launch − test days
	DoneWhen     string                    `json:"done_when"`
	TestDays     int                       `json:"test_days"`    // 0 when it goes without user testing
	UserTesting  bool                      `json:"user_testing"` // false: no handover, no user testing; Launch follows AI testing
	SignOffs     map[string]*store.SignOff `json:"sign_offs"`
	Phase        string                    `json:"phase"`         // build | ai_testing | handover | user_testing | launched
	Stage        string                    `json:"stage"`         // no_dates | not_started | the phase
	Ready        bool                      `json:"ready"`         // user testing signed off: ready to launch
	Next         string                    `json:"next"`          // the step to sign off next ("" once launched)
	Risk         string                    `json:"risk"`          // late | handover_late | behind | ""
	DaysLeft     *int                      `json:"days_left"`     // build & AI testing days until the target handover
	TestingDay   int                       `json:"testing_day"`   // day N of user testing (from the handover)
	TestingUntil string                    `json:"testing_until"` // the last day of user testing
	Testers      []int64                   `json:"testers"`       // the team's user testers (none = any member signs user testing off)
	CanSign      bool                      `json:"can_sign"`      // the viewer may sign the next step off
	CanEdit      bool                      `json:"can_edit"`
	// Missing: what this epic still lacks of what every epic has (older
	// epics made before ATH-976; a new one can't miss anything).
	Missing []string `json:"missing"`
	// UITests: its done issues by their newest UI test (teams that run UI
	// tests; an information line, no sign-off follows from it).
	UITests *store.UITestCounts `json:"ui_tests,omitempty"`
}

func dayOf(s string) (time.Time, bool) {
	t, err := time.Parse("2006-01-02", s)
	return t, err == nil
}

func daysBetween(a, b time.Time) int { return int(math.Round(b.Sub(a).Hours() / 24)) }

// localDay is a stored timestamp's date in loc.
func localDay(ts string, loc *time.Location) string {
	t, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		if len(ts) >= 10 {
			return ts[:10]
		}
		return ""
	}
	return t.In(loc).Format("2006-01-02")
}

// viewEpic works an epic's plan out for today.
func viewEpic(e *store.RoadmapEpic, today string, loc *time.Location, testDays int, testers []int64) *epicView {
	if testDays <= 0 {
		testDays = 7
	}
	p := e.Plan
	if p.NoUserTesting {
		testDays = 0
	}
	v := &epicView{RoadmapEpic: e, StartDate: p.StartDate, LaunchDate: p.LaunchDate, DoneWhen: p.DoneWhen, TestDays: testDays, SignOffs: p.SignOffs, Testers: testers, UserTesting: !p.NoUserTesting}
	if v.Testers == nil {
		v.Testers = []int64{}
	}
	now, _ := dayOf(today)
	launch, hasLaunch := dayOf(p.LaunchDate)
	start, hasStart := dayOf(p.StartDate)
	var handover time.Time
	if hasLaunch {
		handover = launch.AddDate(0, 0, -testDays) // without user testing: build & AI testing run up to the launch
		if v.UserTesting {
			v.HandoverDate = handover.Format("2006-01-02")
		}
	}
	signed := func(step string) bool { return p.SignOffs[step] != nil }
	switch {
	case signed("launch") || e.StateType == "completed":
		v.Phase = "launched"
	default:
		// the step after the last one signed (a hand-over given on the
		// Releases page may come before build and AI testing were signed)
		steps := p.Steps()
		v.Next = steps[0]
		for i, step := range steps[:len(steps)-1] {
			if signed(step) {
				v.Next = steps[i+1]
			}
		}
		v.Phase = v.Next
		if v.Next == "launch" {
			v.Phase, v.Ready = "user_testing", true
			if !v.UserTesting {
				v.Phase = "ai_testing"
			}
		}
	}
	v.Stage = v.Phase
	if v.Phase == "build" && len(p.SignOffs) == 0 {
		if !hasLaunch {
			v.Stage = "no_dates"
		} else if hasStart && start.After(now) {
			v.Stage = "not_started"
		}
	}
	if v.Phase != "launched" {
		total := e.Open + e.InProgress + e.Done
		switch {
		case hasLaunch && launch.Before(now):
			v.Risk = "late"
		case hasLaunch && v.UserTesting && !signed("handover") && handover.Before(now):
			v.Risk = "handover_late"
		case hasStart && hasLaunch && now.After(start) && handover.After(start) && total > 0:
			expected := math.Min(1, now.Sub(start).Hours()/handover.Sub(start).Hours())
			if float64(e.Done)/float64(total) < expected-0.3 {
				v.Risk = "behind"
			}
		}
		if hasLaunch && !signed("handover") {
			from := now
			if hasStart && start.After(now) {
				from = start
			}
			d := daysBetween(from, handover)
			v.DaysLeft = &d
		}
		if so := p.SignOffs["handover"]; so != nil && v.UserTesting && !signed("user_testing") {
			if h, ok := dayOf(localDay(so.At, loc)); ok {
				v.TestingDay = daysBetween(h, now) + 1
				v.TestingUntil = h.AddDate(0, 0, testDays-1).Format("2006-01-02")
			}
		}
	}
	return v
}

// roadmapViews loads the epics of the teams (one when only > 0) worked out for the viewer.
func (s *Server) roadmapViews(ctx context.Context, a *access, teamIDs []int64, only int64) ([]*epicView, error) {
	list, err := s.store.RoadmapEpics(ctx, teamIDs, only)
	if err != nil {
		return nil, err
	}
	today := s.today(ctx, a.uid)
	loc := s.loc(ctx, a.uid)
	settings := map[int64]releaseSettings{}
	projectsOf := map[int64]bool{}
	out := make([]*epicView, 0, len(list))
	for _, e := range list {
		st, ok := settings[e.TeamID]
		if !ok {
			st = s.releaseSettingsOf(ctx, e.TeamID)
			settings[e.TeamID] = st
		}
		v := viewEpic(e, today, loc, st.TestDays, st.Testers)
		v.CanEdit = a.can(e.TeamID, needWrite)
		v.Missing = epicMissing(e.ProjectID, e.AssigneeID, *e.Plan, func() bool {
			has, ok := projectsOf[e.TeamID]
			if !ok {
				has = s.teamHasOpenProjects(ctx, e.TeamID)
				projectsOf[e.TeamID] = has
			}
			return has
		})
		if v.Missing == nil {
			v.Missing = []string{}
		}
		v.CanSign = v.CanEdit && v.Next != "" && (v.Next != "user_testing" || len(v.Testers) == 0 || slices.Contains(v.Testers, a.uid))
		out = append(out, v)
	}
	s.epicUITests(ctx, out)
	return out, nil
}

// epicUITests counts each epic's done issues by their newest UI test, for
// the teams that run UI tests.
func (s *Server) epicUITests(ctx context.Context, list []*epicView) {
	uses := map[int64]bool{}
	var ids []int64
	for _, v := range list {
		on, ok := uses[v.TeamID]
		if !ok {
			on = s.store.TeamHasUITests(ctx, v.TeamID)
			uses[v.TeamID] = on
		}
		if on && v.Done > 0 {
			ids = append(ids, v.ID)
		}
	}
	counts, err := s.store.EpicUITestCounts(ctx, ids)
	if err != nil {
		return
	}
	for _, v := range list {
		if c, ok := counts[v.ID]; ok {
			v.UITests = &c
		}
	}
}

// epicViewOf is one epic worked out for the viewer (nil when it isn't an epic).
func (s *Server) epicViewOf(ctx context.Context, a *access, is *store.Issue) *epicView {
	if !is.IsEpic {
		return nil
	}
	list, err := s.roadmapViews(ctx, a, []int64{is.TeamID}, is.ID)
	if err != nil || len(list) == 0 {
		return nil
	}
	return list[0]
}

// GET /roadmap[?team=KEY]: the epics of the person's teams with their plans.
func (s *Server) handleRoadmap(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := s.accessOf(r)
	teams := a.ids()
	if key := r.URL.Query().Get("team"); key != "" {
		t, err := s.store.GetTeamByKey(ctx, strings.ToUpper(key))
		if err != nil || t == nil || a.teams[t.ID] == "" {
			writeErr(w, http.StatusNotFound, "team not found")
			return
		}
		teams = []int64{t.ID}
	}
	list, err := s.roadmapViews(ctx, a, teams, 0)
	if err != nil {
		s.fail(w, err, "roadmap")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"today": s.today(ctx, a.uid), "epics": list})
}

// PUT /issues/{ref}/plan: change an epic's dates or "Done when", or sign a step off.
func (s *Server) handleEpicPlan(w http.ResponseWriter, r *http.Request) {
	var in planInput
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	a := s.accessOf(r)
	is, err := s.loadIssue(r, a, chi.URLParam(r, "ref"), needWrite)
	if err != nil {
		s.fail(w, err, "issue")
		return
	}
	if err := s.checkPlan(is, in); err != nil {
		s.fail(w, err, "plan")
		return
	}
	if err := s.checkEpicChange(r.Context(), is, is, in); err != nil {
		s.fail(w, err, "plan")
		return
	}
	if err := s.applyPlan(r.Context(), a, s.actorOf(r), is, in); err != nil {
		s.fail(w, err, "plan")
		return
	}
	fresh, err := s.store.GetIssue(r.Context(), is.ID, a.uid)
	if err != nil {
		s.fail(w, err, "issue")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"plan": s.epicViewOf(r.Context(), a, fresh)})
}

// checkPlan validates a plan change before anything is saved.
func (s *Server) checkPlan(is *store.Issue, in planInput) error {
	if !in.any() {
		return nil
	}
	if !is.IsEpic {
		return badRequest(is.Identifier + " is not an epic: only epics have a start date, a target launch date and Done when")
	}
	for _, d := range []*string{in.StartDate, in.LaunchDate} {
		if d != nil && strings.TrimSpace(*d) != "" {
			if _, ok := dayOf(strings.TrimSpace(*d)); !ok {
				return badRequest("dates are YYYY-MM-DD")
			}
		}
	}
	if in.DoneWhen != nil && len(*in.DoneWhen) > 2000 {
		return badRequest("Done when holds up to 2000 characters")
	}
	for _, st := range []string{in.SignOff, in.UndoSignOff} {
		if st != "" && stepLabel[st] == "" {
			return badRequest("steps are build, ai_testing, handover, user_testing and launch")
		}
	}
	return nil
}

// applyPlan changes an epic's plan, records it in the history and tells
// the people concerned. checkPlan ran before.
func (s *Server) applyPlan(ctx context.Context, a *access, who actor, is *store.Issue, in planInput) error {
	if !in.any() {
		return nil
	}
	p, err := s.store.EpicPlanOf(ctx, is.ID)
	if err != nil {
		return err
	}
	var hist []store.History
	rec := func(field, from, to string) {
		hist = append(hist, store.History{IssueID: &is.ID, ActorID: who.idPtr(), ActorApp: who.app, Field: field, FromValue: from, ToValue: to})
	}
	next := *p
	if in.StartDate != nil {
		next.StartDate = strings.TrimSpace(*in.StartDate)
	}
	if in.LaunchDate != nil {
		next.LaunchDate = strings.TrimSpace(*in.LaunchDate)
	}
	if in.DoneWhen != nil {
		next.DoneWhen = strings.TrimSpace(*in.DoneWhen)
	}
	if next.StartDate != "" && next.LaunchDate != "" && next.LaunchDate < next.StartDate {
		return badRequest("the target launch date is before the start date")
	}
	if next.StartDate != p.StartDate || next.LaunchDate != p.LaunchDate || next.DoneWhen != p.DoneWhen {
		if err := s.store.SaveEpicPlan(ctx, &next); err != nil {
			return err
		}
		if next.StartDate != p.StartDate {
			rec("epic_start", p.StartDate, next.StartDate)
		}
		if next.LaunchDate != p.LaunchDate {
			rec("epic_launch", p.LaunchDate, next.LaunchDate)
		}
		if next.DoneWhen != p.DoneWhen {
			rec("done_when", "", "")
		}
	}
	if in.UserTesting != nil && *in.UserTesting == p.NoUserTesting {
		if !*in.UserTesting && (p.SignOffs["handover"] != nil || p.SignOffs["user_testing"] != nil) {
			return badRequest(is.Identifier + " is handed over to the user testers already: take the handover back first")
		}
		if err := s.store.SetEpicUserTesting(ctx, is.ID, *in.UserTesting); err != nil {
			return err
		}
		rec("user_testing", strconv.FormatBool(!*in.UserTesting), strconv.FormatBool(*in.UserTesting))
	}
	launched := false
	if in.UndoSignOff != "" || in.SignOff != "" {
		v := s.epicViewOf(ctx, a, is)
		if v == nil {
			return badRequest(is.Identifier + " is not an epic")
		}
		if st := in.UndoSignOff; st != "" {
			last := ""
			for _, step := range store.EpicSteps {
				if v.SignOffs[step] != nil && (v.UserTesting || (step != "handover" && step != "user_testing")) {
					last = step
				}
			}
			if last != st {
				return badRequest("only the last sign-off (" + strings.ToLower(stepLabel[last]) + ") can be taken back")
			}
			if err := s.store.SetEpicSignOff(ctx, is.ID, st, false, nil); err != nil {
				return err
			}
			if st == "handover" {
				_ = s.store.SetShipHandover(ctx, is.ID, false, nil)
			}
			rec("sign_off_undone", st, "")
		}
		if st := in.SignOff; st != "" {
			if in.UndoSignOff != "" {
				return badRequest("sign off or take a sign-off back, not both")
			}
			switch {
			case v.Phase == "launched":
				return badRequest(is.Identifier + " is launched already")
			case st != v.Next:
				if st == "launch" && v.UserTesting {
					return badRequest("no launch without the user testing sign-off")
				}
				if !v.UserTesting && (st == "handover" || st == "user_testing") {
					return badRequest(is.Identifier + " goes without user testing: Launch follows AI testing")
				}
				return badRequest("next comes " + strings.ToLower(stepLabel[v.Next]) + ": the steps are signed off in order")
			case st == "user_testing" && len(v.Testers) > 0 && !slices.Contains(v.Testers, a.uid):
				return errForbidden("only the team's user testers sign user testing off")
			}
			if err := s.store.SetEpicSignOff(ctx, is.ID, st, true, who.idPtr()); err != nil {
				return err
			}
			if st == "handover" && len(v.Testers) > 0 { // the epic's issues go to the testers' To test list too
				_ = s.store.SetShipHandover(ctx, is.ID, true, who.idPtr())
			}
			rec("sign_off", "", st)
			launched = st == "launch"
			s.afterSignOff(ctx, who, is, st, v)
		}
	}
	for _, h := range hist {
		_ = s.store.AddHistory(ctx, h)
	}
	if launched && is.StateType != "completed" {
		state := "completed"
		if _, err := s.updateIssue(ctx, a, who, is, issueInput{State: state}); err != nil {
			s.log.Warn("epic launch: complete", "epic", is.Identifier, "err", err)
		}
	}
	s.send(ctx, change{Kind: "issue", TeamIDs: []int64{is.TeamID}, IDs: []int64{is.ID}, ActorID: who.id})
	s.send(ctx, change{Kind: "epic", TeamIDs: []int64{is.TeamID}, IDs: []int64{is.ID}, ActorID: who.id})
	return nil
}

// afterSignOff tells who comes next: the testers at the handover, the owner
// when users signed testing off.
func (s *Server) afterSignOff(ctx context.Context, who actor, is *store.Issue, step string, v *epicView) {
	link := who.base + "/issue/" + is.Identifier
	team := is.TeamID
	switch step {
	case "handover":
		until := s.boxToday().AddDate(0, 0, v.TestDays-1).Format("Jan 2")
		for _, uid := range v.Testers {
			s.notifyPerson(ctx, store.Notification{UserID: uid, Kind: "to_test", IssueID: &is.ID, TeamID: &team, ActorID: who.idPtr(), ActorApp: who.app,
				Title: fmt.Sprintf("%s is handed over: user testing until %s", is.Identifier, until), Body: is.Title}, link)
		}
	case "user_testing":
		if is.AssigneeID != nil {
			s.notifyPerson(ctx, store.Notification{UserID: *is.AssigneeID, Kind: "status", IssueID: &is.ID, TeamID: &team, ActorID: who.idPtr(), ActorApp: who.app,
				Title: fmt.Sprintf("%s signed off user testing of %s: ready to launch", who.name, is.Identifier), Body: is.Title}, link)
		}
	}
}

// epicTestReminderJob reminds the user testers the day before an epic's
// user testing days run out (once per handover).
func (s *Server) epicTestReminderJob(ctx context.Context) {
	rows, err := s.store.DB.QueryContext(ctx, `SELECT DISTINCT i.team_id FROM epic_plans p JOIN issues i ON i.id = p.issue_id
		WHERE p.handed_over_at IS NOT NULL AND p.user_tested_at IS NULL AND p.launched_at IS NULL AND p.test_reminded_at IS NULL AND i.deleted_at IS NULL`)
	if err != nil {
		return
	}
	var teams []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			teams = append(teams, id)
		}
	}
	rows.Close()
	base := strings.TrimRight(s.cfg.BaseURL, "/")
	for _, tid := range teams {
		st := s.releaseSettingsOf(ctx, tid)
		if st.Enabled && st.userTesting() {
			continue // the Releases page's own reminders count the epic's days (the hand-over is shared)
		}
		list, err := s.store.RoadmapEpics(ctx, []int64{tid}, 0)
		if err != nil {
			continue
		}
		today := s.boxToday().Format("2006-01-02")
		for _, e := range list {
			v := viewEpic(e, today, s.boxToday().Location(), st.TestDays, st.Testers)
			if v.Phase != "user_testing" || v.Ready || v.TestingDay < v.TestDays-1 || e.Plan.TestRemindedAt != nil {
				continue
			}
			if !s.store.MarkEpicTestReminded(ctx, e.ID) {
				continue
			}
			what := fmt.Sprintf("Test %s by tomorrow (day %d of %d)", e.Identifier, v.TestingDay, v.TestDays)
			if v.TestingDay == v.TestDays {
				what = fmt.Sprintf("Test %s today: its last user testing day", e.Identifier)
			} else if v.TestingDay > v.TestDays {
				what = fmt.Sprintf("%s waits for its user test sign-off: the %d days ran out", e.Identifier, v.TestDays)
			}
			to := v.Testers
			if len(to) == 0 && e.AssigneeID != nil {
				to = []int64{*e.AssigneeID}
			}
			id, team := e.ID, e.TeamID
			for _, uid := range to {
				s.notifyPerson(ctx, store.Notification{UserID: uid, Kind: "to_test", IssueID: &id, TeamID: &team, ActorApp: "system",
					Title: what, Body: e.Title}, base+"/issue/"+e.Identifier)
			}
		}
	}
}
