package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// planned adds what every epic needs (Done when, start, target launch) to a
// new epic's body, keeping what the test set itself.
func planned(m map[string]any) map[string]any {
	day := func(n int) string { return time.Now().AddDate(0, 0, n).Format("2006-01-02") }
	for k, v := range map[string]any{"done_when": "It works for everyone", "start_date": day(-1), "launch_date": day(30)} {
		if _, ok := m[k]; !ok {
			m[k] = v
		}
	}
	if s, ok := m["start_date"].(string); ok && m["launch_date"].(string) < s {
		m["start_date"] = m["launch_date"]
	}
	return m
}

// ATH-976: an epic has a project (when the team has open projects), a lead,
// Done when, a start date and a target launch date.
func TestEpicFieldsRequired(t *testing.T) {
	s, h := apiServer(t)
	alex := person(t, s, h, "alex@example.com", "Alex", "admin")
	var web store.Team
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Web", "key": "WEB", "preset": "software"}, 201, &web)
	day := func(n int) string { return time.Now().AddDate(0, 0, n).Format("2006-01-02") }
	fail := func(method, path string, body any, want ...string) {
		t.Helper()
		b, _ := json.Marshal(body)
		code, resp := alex.raw(method, path, "application/json", b)
		if code != 400 {
			t.Fatalf("%s %s: want 400, got %d: %s", method, path, code, resp)
		}
		for _, w := range want {
			if !strings.Contains(string(resp), w) {
				t.Fatalf("%s %s: %q not in %s", method, path, w, resp)
			}
		}
	}

	// a team without projects: no project asked for
	fail("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Bare", "is_epic": true}, "Done when", "a start date", "a target launch date")
	fail("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "No lead", "is_epic": true, "assignee_id": 0,
		"done_when": "x", "start_date": day(0), "launch_date": day(10)}, "a lead")
	fail("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Backwards", "is_epic": true,
		"done_when": "x", "start_date": day(10), "launch_date": day(0)}, "before the start date")
	var e1 store.Issue
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Meetings", "is_epic": true,
		"done_when": "Meetings are on", "start_date": day(0), "launch_date": day(30)}, 201, &e1)
	if e1.AssigneeID == nil {
		t.Fatal("the new epic has no lead (the team's default assignee is its creator)")
	}

	// with an open project in the team, a new epic needs one
	var proj store.Project
	alex.do("POST", "/api/v1/projects", map[string]any{"name": "Relaunch", "team_ids": []int64{web.ID}}, 201, &proj)
	fail("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Agenda", "is_epic": true,
		"done_when": "x", "start_date": day(0), "launch_date": day(10)}, "a project")
	var e2 store.Issue
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Agenda", "is_epic": true, "project_id": proj.ID,
		"done_when": "x", "start_date": day(0), "launch_date": day(10)}, 201, &e2)

	// nothing can be taken away from an epic
	fail("PATCH", "/api/v1/issues/"+e2.Identifier, map[string]any{"project_id": 0}, "can't be without a project")
	fail("PATCH", "/api/v1/issues/"+e2.Identifier, map[string]any{"assignee_id": 0}, "a lead")
	fail("PATCH", "/api/v1/issues/"+e2.Identifier, map[string]any{"done_when": " "}, "Done when")
	fail("PUT", "/api/v1/issues/"+e2.Identifier+"/plan", map[string]any{"launch_date": ""}, "a target launch date")
	alex.do("PUT", "/api/v1/issues/"+e2.Identifier+"/plan", map[string]any{"launch_date": day(20)}, 200, nil)
	alex.do("PATCH", "/api/v1/issues/"+e2.Identifier, map[string]any{"title": "Agenda v2"}, 200, nil)

	// an older epic missing some keeps working and says what it misses
	if _, err := s.store.DB.Exec(`UPDATE epic_plans SET done_when = '' WHERE issue_id = ?`, e1.ID); err != nil {
		t.Fatal(err)
	}
	alex.do("PATCH", "/api/v1/issues/"+e1.Identifier, map[string]any{"title": "Meetings v2"}, 200, nil)
	var rm struct {
		Epics []struct {
			Identifier string   `json:"identifier"`
			Missing    []string `json:"missing"`
		} `json:"epics"`
	}
	alex.do("GET", "/api/v1/roadmap", nil, 200, &rm)
	for _, e := range rm.Epics {
		want := map[string]string{e1.Identifier: needProject + "," + needDoneWhen, e2.Identifier: ""}[e.Identifier]
		if got := strings.Join(e.Missing, ","); got != want {
			t.Fatalf("%s missing %q, want %q", e.Identifier, got, want)
		}
	}

	// an issue becomes an epic only with everything at once
	var is store.Issue
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Search"}, 201, &is)
	fail("PATCH", "/api/v1/issues/"+is.Identifier, map[string]any{"is_epic": true}, "To make "+is.Identifier+" an epic", "a project", "Done when")
	alex.do("PATCH", "/api/v1/issues/"+is.Identifier, map[string]any{"is_epic": true, "project_id": proj.ID,
		"done_when": "Search finds it", "start_date": day(0), "launch_date": day(14)}, 200, &is)
	if !is.IsEpic {
		t.Fatal("not an epic")
	}
	// and back into an issue needs nothing
	alex.do("PATCH", "/api/v1/issues/"+is.Identifier, map[string]any{"is_epic": false, "project_id": 0}, 200, nil)
}
