package server

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

type roadmapOut struct {
	Today string      `json:"today"`
	Epics []*epicView `json:"epics"`
}

// Epics are planned on the Roadmap: a start, a target launch and Done when;
// the handover is worked back (launch − 7 days) and the testing flow moves
// on by sign-offs, in order, user testing by the team's user testers only.
func TestRoadmapEpicPlan(t *testing.T) {
	s, h := apiServer(t)
	alex := person(t, s, h, "alex@example.com", "Alex", "admin")
	marie := person(t, s, h, "marie@example.com", "Marie", "member")
	arno := person(t, s, h, "arno@example.com", "Arno", "member")
	var web store.Team
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Web", "key": "WEB", "preset": "software"}, 201, &web)
	alex.do("POST", "/api/v1/teams/WEB/members", map[string]any{"user_id": marie.user.ID, "role": "member"}, 200, nil)
	alex.do("POST", "/api/v1/teams/WEB/members", map[string]any{"user_id": arno.user.ID, "role": "member"}, 200, nil)
	alex.do("PUT", "/api/v1/teams/WEB/releases/settings", map[string]any{"testers": []int64{marie.user.ID}}, 200, nil)

	today := time.Now().Format("2006-01-02")
	day := func(n int) string { return time.Now().AddDate(0, 0, n).Format("2006-01-02") }

	// an epic made with its plan (as Pocket AI's create issue does)
	var epic store.Issue
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Meetings", "is_epic": true,
		"start_date": day(-10), "launch_date": day(20), "done_when": "Meetings are on for everyone"}, 201, &epic)
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Agenda", "epic_id": epic.Identifier, "state": "completed"}, 201, nil)
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Notes", "epic_id": epic.Identifier, "state": "started"}, 201, nil)
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Invites", "epic_id": epic.Identifier}, 201, nil)
	// a plan only for epics
	var plain store.Issue
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Plain"}, 201, &plain)
	if c := alex.status("PATCH", "/api/v1/issues/"+plain.Identifier, map[string]any{"launch_date": day(3)}); c != 400 {
		t.Fatalf("plan on a plain issue: %d", c)
	}

	var rm roadmapOut
	alex.do("GET", "/api/v1/roadmap", nil, 200, &rm)
	if rm.Today != today || len(rm.Epics) != 1 {
		t.Fatalf("roadmap: %s %d", rm.Today, len(rm.Epics))
	}
	e := rm.Epics[0]
	if e.LaunchDate != day(20) || e.HandoverDate != day(13) || e.DoneWhen != "Meetings are on for everyone" || e.TestDays != 7 {
		t.Fatalf("plan: %+v", e)
	}
	if e.Open != 1 || e.InProgress != 1 || e.Done != 1 || e.Phase != "build" || e.Stage != "build" || e.Next != "build" {
		t.Fatalf("counts/phase: %+v", e)
	}
	if e.DaysLeft == nil || *e.DaysLeft != 13 {
		t.Fatalf("days left: %v", e.DaysLeft)
	}

	// launch before start is refused; dates move on the epic page (PATCH) and by PUT plan
	if c := alex.status("PUT", "/api/v1/issues/"+epic.Identifier+"/plan", map[string]any{"launch_date": day(-20)}); c != 400 {
		t.Fatalf("launch before start: %d", c)
	}
	alex.do("PATCH", "/api/v1/issues/"+epic.Identifier, map[string]any{"launch_date": day(30)}, 200, nil)

	// sign-offs go in order
	if c := arno.status("PUT", "/api/v1/issues/"+epic.Identifier+"/plan", map[string]any{"sign_off": "handover"}); c != 400 {
		t.Fatalf("out of order: %d", c)
	}
	if c := arno.status("PUT", "/api/v1/issues/"+epic.Identifier+"/plan", map[string]any{"sign_off": "launch"}); c != 400 {
		t.Fatalf("launch without user testing: %d", c)
	}
	var out struct {
		Plan *epicView `json:"plan"`
	}
	arno.do("PUT", "/api/v1/issues/"+epic.Identifier+"/plan", map[string]any{"sign_off": "build"}, 200, &out)
	if out.Plan.Phase != "ai_testing" || out.Plan.SignOffs["build"] == nil || *out.Plan.SignOffs["build"].By != arno.user.ID {
		t.Fatalf("build signed: %+v", out.Plan)
	}
	// only the last sign-off can be taken back
	arno.do("PUT", "/api/v1/issues/"+epic.Identifier+"/plan", map[string]any{"sign_off": "ai_testing"}, 200, nil)
	if c := arno.status("PUT", "/api/v1/issues/"+epic.Identifier+"/plan", map[string]any{"undo_sign_off": "build"}); c != 400 {
		t.Fatalf("undo not last: %d", c)
	}
	arno.do("PUT", "/api/v1/issues/"+epic.Identifier+"/plan", map[string]any{"undo_sign_off": "ai_testing"}, 200, &out)
	if out.Plan.Phase != "ai_testing" {
		t.Fatalf("undo: %s", out.Plan.Phase)
	}
	arno.do("PUT", "/api/v1/issues/"+epic.Identifier+"/plan", map[string]any{"sign_off": "ai_testing"}, 200, nil)
	arno.do("PATCH", "/api/v1/issues/"+epic.Identifier, map[string]any{"sign_off": "handover"}, 200, nil) // the AI tools' way
	alex.do("GET", "/api/v1/roadmap?team=web", nil, 200, &rm)
	e = rm.Epics[0]
	if e.Phase != "user_testing" || e.TestingDay != 1 || e.TestingUntil != day(6) || e.DaysLeft != nil {
		t.Fatalf("user testing: %+v", e)
	}
	// the testers were told
	var inbox struct {
		Items []store.Notification `json:"notifications"`
	}
	marie.do("GET", "/api/v1/notifications", nil, 200, &inbox)
	found := false
	for _, n := range inbox.Items {
		if n.Kind == "to_test" && n.IssueID != nil && *n.IssueID == epic.ID {
			found = true
		}
	}
	if !found {
		t.Fatalf("tester not told: %+v", inbox.Items)
	}
	// the hand-over is shared with the Releases page: the epic is handed over there too
	var ship struct {
		HandedOverAt *string `json:"handed_over_at"`
	}
	var rel map[string]json.RawMessage
	alex.do("GET", "/api/v1/issues/"+epic.Identifier+"/release", nil, 200, &rel)
	_ = json.Unmarshal(rel["ship"], &ship)
	if ship.HandedOverAt == nil {
		t.Fatalf("not handed over on Releases: %s", rel["ship"])
	}
	// only user testers sign user testing off
	if c := arno.status("PUT", "/api/v1/issues/"+epic.Identifier+"/plan", map[string]any{"sign_off": "user_testing"}); c != 403 {
		t.Fatalf("non-tester user test: %d", c)
	}
	marie.do("PUT", "/api/v1/issues/"+epic.Identifier+"/plan", map[string]any{"sign_off": "user_testing"}, 200, &out)
	if !out.Plan.Ready || out.Plan.Next != "launch" {
		t.Fatalf("ready: %+v", out.Plan)
	}
	// launching completes the epic
	arno.do("PUT", "/api/v1/issues/"+epic.Identifier+"/plan", map[string]any{"sign_off": "launch"}, 200, &out)
	var d IssueDetail
	alex.do("GET", "/api/v1/issues/"+epic.Identifier, nil, 200, &d)
	if d.StateType != "completed" || d.EpicPlan == nil || d.EpicPlan.Phase != "launched" {
		t.Fatalf("launched: %s %+v", d.StateType, d.EpicPlan)
	}
	// history keeps the plan's changes
	n := 0
	for _, x := range d.History {
		switch x.Field {
		case "epic_start", "epic_launch", "done_when", "sign_off", "sign_off_undone":
			n++
		}
	}
	if n < 8 {
		t.Fatalf("history: %d plan entries", n)
	}
}

// The plan's arithmetic: stages, risks and days.
func TestViewEpic(t *testing.T) {
	e := func(start, launch string, open, done int) *store.RoadmapEpic {
		return &store.RoadmapEpic{StateType: "started", Open: open, Done: done, Plan: &store.EpicPlan{StartDate: start, LaunchDate: launch, SignOffs: map[string]*store.SignOff{}}}
	}
	today := "2027-01-10"
	cases := []struct {
		name        string
		e           *store.RoadmapEpic
		stage, risk string
	}{
		{"no dates", e("", "", 1, 0), "no_dates", ""},
		{"not started", e("2027-01-20", "2027-02-20", 1, 0), "not_started", ""},
		{"late", e("2026-12-01", "2027-01-05", 1, 1), "build", "late"},
		{"handover passed", e("2026-12-01", "2027-01-14", 1, 1), "build", "handover_late"},
		{"behind", e("2026-12-01", "2027-01-31", 9, 1), "build", "behind"},
		{"on track", e("2026-12-01", "2027-01-31", 1, 9), "build", ""},
	}
	for _, c := range cases {
		v := viewEpic(c.e, today, time.UTC, 7, nil)
		if v.Stage != c.stage || v.Risk != c.risk {
			t.Errorf("%s: stage %s risk %s", c.name, v.Stage, v.Risk)
		}
	}
	v := viewEpic(e("2027-01-20", "2027-02-20", 1, 0), today, time.UTC, 7, nil)
	if v.HandoverDate != "2027-02-13" || v.DaysLeft == nil || *v.DaysLeft != 24 {
		t.Errorf("not started: handover %s days %v", v.HandoverDate, v.DaysLeft)
	}
}

// A hand-over given on the Releases page (an epic's Release box) shows on
// the Roadmap, and taking it back there takes it back on both.
func TestRoadmapReleaseHandover(t *testing.T) {
	s, h := apiServer(t)
	alex := person(t, s, h, "alex@example.com", "Alex", "admin")
	var web store.Team
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Web", "key": "WEB", "preset": "software"}, 201, &web)
	alex.do("PUT", "/api/v1/teams/WEB/releases/settings", map[string]any{"testers": []int64{alex.user.ID}}, 200, nil)
	var epic store.Issue
	alex.do("POST", "/api/v1/issues", planned(map[string]any{"team_id": web.ID, "title": "Meetings", "is_epic": true, "launch_date": time.Now().AddDate(0, 0, 9).Format("2006-01-02")}), 201, &epic)
	alex.do("PUT", "/api/v1/issues/"+epic.Identifier+"/release", map[string]any{"handed_over": true}, 200, nil)
	var rm roadmapOut
	alex.do("GET", "/api/v1/roadmap", nil, 200, &rm)
	if e := rm.Epics[0]; e.Phase != "user_testing" || e.SignOffs["handover"] == nil || e.TestingDay != 1 {
		t.Fatalf("release hand-over on the roadmap: %+v", e)
	}
	var out struct {
		Plan *epicView `json:"plan"`
	}
	alex.do("PUT", "/api/v1/issues/"+epic.Identifier+"/plan", map[string]any{"undo_sign_off": "handover"}, 200, &out)
	if out.Plan.Phase != "build" || out.Plan.SignOffs["handover"] != nil {
		t.Fatalf("undo: %+v", out.Plan)
	}
}
