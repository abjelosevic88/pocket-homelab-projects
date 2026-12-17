package server

import (
	"testing"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// A done issue whose sub-issue isn't done yet says what it waits for
// (sub_open), so the page doesn't offer to test a part that isn't built.
func TestReleaseSubOpen(t *testing.T) {
	releaseAsync = false
	defer func() { releaseAsync = true }()
	s, h := apiServer(t)
	alex := person(t, s, h, "alex@example.com", "Alex", "admin")
	var team store.Team
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Web", "key": "WEB", "preset": "software"}, 201, &team)
	alex.do("PUT", "/api/v1/teams/WEB/releases/settings", map[string]any{"enabled": true}, 200, nil)
	if _, err := s.store.DB.Exec(`UPDATE team_releases SET since = '2000-01-01'`); err != nil {
		t.Fatal(err)
	}
	var states []store.State
	alex.do("GET", "/api/v1/teams/WEB/states", nil, 200, &states)
	var done int64
	for _, x := range states {
		if x.Type == "completed" && done == 0 {
			done = x.ID
		}
	}
	var parent, part store.Issue
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": team.ID, "title": "Sessions close"}, 201, &parent)
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": team.ID, "title": "To-dos after a session", "parent_id": parent.ID}, 201, &part)
	alex.do("PATCH", "/api/v1/issues/"+parent.Identifier, map[string]any{"state_id": done}, 200, nil)

	rows, err := s.shipRows(t.Context(), team.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	p := rows[parent.ID]
	if p == nil || p.SubTotal != 1 || len(p.SubOpen) != 1 || p.SubOpen[0].Identifier != part.Identifier || p.SubOpen[0].StateName == "" {
		t.Fatalf("parent waits for its open part: %+v", p)
	}
	alex.do("PATCH", "/api/v1/issues/"+part.Identifier, map[string]any{"state_id": done}, 200, nil)
	rows, _ = s.shipRows(t.Context(), team.ID, 0)
	if p := rows[parent.ID]; p == nil || len(p.SubOpen) != 0 {
		t.Fatalf("done part: nothing open: %+v", p)
	}
}
