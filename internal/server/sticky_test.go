package server

import (
	"testing"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// A sticky note is its writer's alone: the issue shows it to them, not to a
// teammate; an empty body removes it.
func TestStickyNote(t *testing.T) {
	s, h := apiServer(t)
	alex := person(t, s, h, "alex@example.com", "Alex", "admin")
	ben := person(t, s, h, "ben@example.com", "Ben", "member")
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Web", "key": "WEB", "preset": "software"}, 201, nil)
	alex.do("POST", "/api/v1/teams/WEB/members", map[string]any{"user_id": ben.user.ID, "role": "member"}, 200, nil)
	var is store.Issue
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": 1, "title": "Invite flow"}, 201, &is)

	type detail struct {
		Sticky *store.Sticky `json:"sticky"`
	}
	var out struct {
		Sticky *store.Sticky `json:"sticky"`
	}
	alex.do("PUT", "/api/v1/issues/"+is.Identifier+"/sticky", map[string]any{"body": "  waiting on review  ", "color": "nope"}, 200, &out)
	if out.Sticky == nil || out.Sticky.Body != "waiting on review" || out.Sticky.Color != "yellow" {
		t.Fatalf("saved: %+v", out.Sticky)
	}
	alex.do("PUT", "/api/v1/issues/"+is.Identifier+"/sticky", map[string]any{"body": "blocked on setup", "color": "red"}, 200, nil)
	var d detail
	alex.do("GET", "/api/v1/issues/"+is.Identifier, nil, 200, &d)
	if d.Sticky == nil || d.Sticky.Body != "blocked on setup" || d.Sticky.Color != "red" {
		t.Fatalf("detail: %+v", d.Sticky)
	}
	var bd detail
	ben.do("GET", "/api/v1/issues/"+is.Identifier, nil, 200, &bd)
	if bd.Sticky != nil {
		t.Fatal("a teammate sees the note")
	}
	alex.do("PUT", "/api/v1/issues/"+is.Identifier+"/sticky", map[string]any{"body": " "}, 200, nil)
	d = detail{}
	alex.do("GET", "/api/v1/issues/"+is.Identifier, nil, 200, &d)
	if d.Sticky != nil {
		t.Fatal("empty body kept the note")
	}
}
