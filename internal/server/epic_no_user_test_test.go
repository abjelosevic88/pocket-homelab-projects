package server

import (
	"testing"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// ATH-975: an epic may go without user testing: no handover call, no user
// testers' days, Launch follows AI testing, and its issues don't wait for
// the user testers on the Releases page.
func TestEpicWithoutUserTesting(t *testing.T) {
	s, h := apiServer(t)
	alex := person(t, s, h, "alex@example.com", "Alex", "admin")
	marie := person(t, s, h, "marie@example.com", "Marie", "member")
	var team store.Team
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Web", "key": "WEB", "preset": "software"}, 201, &team)
	alex.do("POST", "/api/v1/teams/WEB/members", map[string]any{"user_id": marie.user.ID, "role": "member"}, 200, nil)
	alex.do("PUT", "/api/v1/teams/WEB/releases/settings", map[string]any{"enabled": true, "repo": "acme/app"}, 200, nil)
	alex.do("PUT", "/api/v1/teams/WEB/releases/settings", map[string]any{"testers": []int64{marie.user.ID}}, 200, nil)

	var epic store.Issue
	alex.do("POST", "/api/v1/issues", planned(map[string]any{"team_id": team.ID, "title": "Clean up CI", "is_epic": true}), 201, &epic)
	type planOut struct {
		Plan struct {
			UserTesting  bool   `json:"user_testing"`
			TestDays     int    `json:"test_days"`
			HandoverDate string `json:"handover_date"`
			Next         string `json:"next"`
			Phase        string `json:"phase"`
			Ready        bool   `json:"ready"`
		} `json:"plan"`
	}
	plan := func(body map[string]any) planOut {
		var out planOut
		alex.do("PUT", "/api/v1/issues/"+epic.Identifier+"/plan", body, 200, &out)
		return out
	}
	if p := plan(map[string]any{"done_when": "CI runs in 5 minutes"}).Plan; !p.UserTesting || p.TestDays != 7 || p.HandoverDate == "" {
		t.Fatalf("an epic tests with users by default: %+v", p)
	}
	p := plan(map[string]any{"user_testing": false}).Plan
	if p.UserTesting || p.TestDays != 0 || p.HandoverDate != "" || p.Next != "build" {
		t.Fatalf("without user testing: %+v", p)
	}
	plan(map[string]any{"sign_off": "build"})
	if p := plan(map[string]any{"sign_off": "ai_testing"}).Plan; p.Next != "launch" || !p.Ready || p.Phase != "ai_testing" {
		t.Fatalf("after AI testing it is ready to launch: %+v", p)
	}
	if c := alex.status("PUT", "/api/v1/issues/"+epic.Identifier+"/plan", map[string]any{"sign_off": "handover"}); c != 400 {
		t.Fatalf("a handover without user testing: %d", c)
	}

	// its issue: the engineer's test is enough, it never waits for Marie
	var states []store.State
	alex.do("GET", "/api/v1/teams/WEB/states", nil, 200, &states)
	var done int64
	for _, x := range states {
		if x.Type == "completed" && done == 0 {
			done = x.ID
		}
	}
	var is store.Issue
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": team.ID, "title": "Cache the deps", "epic": epic.Identifier}, 201, &is)
	alex.do("PATCH", "/api/v1/issues/"+is.Identifier, map[string]any{"state_id": done}, 200, nil)
	if c := alex.status("PUT", "/api/v1/issues/"+is.Identifier+"/release", map[string]any{"handed_over": true}); c != 400 {
		t.Fatalf("hand-over of an issue that goes without user testing: %d", c)
	}
	alex.do("PUT", "/api/v1/issues/"+is.Identifier+"/release", map[string]any{"tested": true}, 200, nil)
	var v struct {
		ToTest []shipRow `json:"to_test"`
	}
	alex.do("GET", "/api/v1/teams/WEB/releases", nil, 200, &v)
	if len(v.ToTest) != 0 {
		t.Fatalf("nothing waits for the user testers: %+v", v.ToTest)
	}
	rows, err := s.shipRows(t.Context(), team.ID, is.ID)
	if err != nil || rows[is.ID] == nil || !rows[is.ID].NoUserTest || !rows[is.ID].testsDone(s.releaseSettingsOf(t.Context(), team.ID)) {
		t.Fatalf("the engineer test is enough: %+v %v", rows[is.ID], err)
	}

	// made without user testing right away
	var ci store.Issue
	alex.do("POST", "/api/v1/issues", planned(map[string]any{"team_id": team.ID, "title": "Lint rules", "is_epic": true, "user_testing": false}), 201, &ci)
	var d struct {
		EpicPlan struct {
			UserTesting bool `json:"user_testing"`
		} `json:"epic_plan"`
	}
	alex.do("GET", "/api/v1/issues/"+ci.Identifier, nil, 200, &d)
	if d.EpicPlan.UserTesting {
		t.Fatal("a new epic made without user testing has it")
	}

	// back on: the handover comes after AI testing again
	if p := plan(map[string]any{"user_testing": true}).Plan; !p.UserTesting || p.Next != "handover" || p.TestDays != 7 {
		t.Fatalf("user testing back on: %+v", p)
	}
	plan(map[string]any{"sign_off": "handover"})
	if c := alex.status("PUT", "/api/v1/issues/"+epic.Identifier+"/plan", map[string]any{"user_testing": false}); c != 400 {
		t.Fatalf("switching off after the handover: %d", c)
	}
}
