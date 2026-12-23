package server

import (
	"strings"
	"testing"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// A project's letters stand in front of its issues' numbers instead of the
// team key; the number stays, and every old way to write the issue opens it.
func TestTicketLetters(t *testing.T) {
	s, h := apiServer(t)
	alex := person(t, s, h, "alex@example.com", "Alex", "admin")
	var web, ops store.Team
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Web", "key": "WEB", "preset": "software"}, 201, &web)
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Ops", "key": "OPS", "preset": "software"}, 201, &ops)

	var sug struct {
		Letters string `json:"letters"`
	}
	alex.do("GET", "/api/v1/teams/WEB/letters/suggest?name=Checkout", nil, 200, &sug)
	if sug.Letters != "CH" {
		t.Fatalf("suggested %q for Checkout", sug.Letters)
	}
	alex.do("GET", "/api/v1/teams/WEB/letters/suggest?name=Build+the+new+checkout+for+shops", nil, 200, &sug)
	if sug.Letters != "CS" {
		t.Fatalf("suggested %q for the long name", sug.Letters)
	}

	// a new project takes its letters with it, for its first team
	var checkout, search store.Project
	alex.do("POST", "/api/v1/projects", map[string]any{"name": "Checkout", "team_ids": []int64{web.ID, ops.ID}, "status": "started", "letters": "ch"}, 201, &checkout)
	alex.do("POST", "/api/v1/projects", map[string]any{"name": "Search", "team_ids": []int64{web.ID}, "status": "started"}, 201, &search)

	var plain, a, sub, epic, theirs store.Issue
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Loose end"}, 201, &plain)
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Card form", "project_id": checkout.ID}, 201, &a)
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Card icons", "parent_id": a.ID, "project_id": checkout.ID}, 201, &sub)
	alex.do("POST", "/api/v1/issues", planned(map[string]any{"team_id": web.ID, "title": "Faster lookup", "is_epic": true, "project_id": search.ID}), 201, &epic)
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": ops.ID, "title": "Theirs", "project_id": checkout.ID}, 201, &theirs)
	if plain.Identifier != "WEB-1" || a.Identifier != "CH-2" || sub.Identifier != "CH-3" || epic.Identifier != "WEB-4" {
		t.Fatalf("identifiers: %q %q %q %q", plain.Identifier, a.Identifier, sub.Identifier, epic.Identifier)
	}
	if theirs.Identifier != "OPS-1" { // CH is Web's name for the project
		t.Fatalf("the other team's issue of the project: %q", theirs.Identifier)
	}

	// an issue reads by its own project, also inside an epic of another project
	var got store.Issue
	alex.do("PATCH", "/api/v1/issues/CH-2", map[string]any{"epic_id": epic.ID}, 200, &got)
	if got.Identifier != "CH-2" || got.EpicIdentifier != "WEB-4" {
		t.Fatalf("in an epic of another project: %q in %q", got.Identifier, got.EpicIdentifier)
	}
	alex.do("PUT", "/api/v1/teams/WEB/letters", map[string]any{"project_id": search.ID, "letters": "SE"}, 200, nil)
	alex.do("GET", "/api/v1/issues/CH-2", nil, 200, &got)
	if got.EpicIdentifier != "SE-4" {
		t.Fatalf("the epic reads by its project: %q", got.EpicIdentifier)
	}

	// every way to write it opens it: the team key, the letters, any case
	for _, ref := range []string{"CH-2", "WEB-2", "ch-2"} {
		alex.do("GET", "/api/v1/issues/"+ref, nil, 200, &got)
		if got.ID != a.ID || got.Identifier != "CH-2" {
			t.Fatalf("%s opened %d %q", ref, got.ID, got.Identifier)
		}
	}
	alex.do("GET", "/api/v1/issues/CH-1", nil, 200, &got) // the number is the team's: CH-1 is its issue 1
	if got.ID != plain.ID || got.Identifier != "WEB-1" {
		t.Fatalf("CH-1 opened %d %q", got.ID, got.Identifier)
	}
	var list struct {
		Issues []store.Issue `json:"issues"`
		Total  int           `json:"total"`
	}
	alex.do("GET", "/api/v1/issues?q=CH-2", nil, 200, &list)
	if list.Total != 1 || list.Issues[0].ID != a.ID {
		t.Fatalf("search by identifier: %d", list.Total)
	}
	alex.do("GET", "/api/v1/issues?team=WEB&q=ch", nil, 200, &list) // the search index knows the letters
	if list.Total != 2 {
		t.Fatalf("search by letters: %d", list.Total)
	}

	// the team says its letters (links in text, the agents' workspace check)
	var teams []store.Team
	alex.do("GET", "/api/v1/teams", nil, 200, &teams)
	for _, tm := range teams {
		if tm.Key == "WEB" && (len(tm.Letters) != 2 || tm.Letters[0].Letters != "CH" || tm.Letters[0].ProjectID == nil || *tm.Letters[0].ProjectID != checkout.ID) {
			t.Fatalf("team letters: %+v", tm.Letters)
		}
		if tm.Key == "OPS" && len(tm.Letters) != 0 {
			t.Fatalf("the other team's letters: %+v", tm.Letters)
		}
	}
	webTeam, _ := s.store.GetTeam(t.Context(), web.ID)
	if ids := s.teamIdents(webTeam, "ch-2-card fixes WEB-1 and OPS-9 and XX-2"); strings.Join(ids, ",") != "CH-2,WEB-1" {
		t.Fatalf("identifiers in a branch and a message: %v", ids)
	}
	// in a branch or a pull request, letters count only for an issue that goes by them:
	// "ch-1" is not issue 1 just because the team has letters CH
	if is := s.issueOfTeam(t.Context(), webTeam, "CH-2"); is == nil || is.ID != a.ID {
		t.Fatal("ch-2 in a branch is not the project's issue")
	}
	if is := s.issueOfTeam(t.Context(), webTeam, "WEB-2"); is == nil || is.ID != a.ID {
		t.Fatal("web-2 in a branch is not the issue")
	}
	if is := s.issueOfTeam(t.Context(), webTeam, "CH-1"); is != nil {
		t.Fatalf("ch-1 in a branch became %s", is.Identifier)
	}

	// letters are one team's: nobody else's letters, nobody's key, one project's
	var e struct {
		Error string `json:"error"`
	}
	alex.do("PUT", "/api/v1/teams/OPS/letters", map[string]any{"project_id": checkout.ID, "letters": "CH"}, 409, &e)
	if !strings.Contains(e.Error, "another team") || !strings.Contains(e.Error, "is free") {
		t.Fatalf("taken by another team: %q", e.Error)
	}
	alex.do("PUT", "/api/v1/teams/OPS/letters", map[string]any{"project_id": checkout.ID, "letters": "WEB"}, 409, nil)
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Charts", "key": "CH", "preset": "software"}, 400, nil)
	alex.do("PATCH", "/api/v1/teams/OPS", map[string]any{"key": "CH"}, 400, nil)
	alex.do("PUT", "/api/v1/teams/WEB/letters", map[string]any{"project_id": search.ID, "letters": "CH"}, 409, &e)
	if !strings.Contains(e.Error, "the project Checkout") {
		t.Fatalf("taken in the same team: %q", e.Error)
	}
	alex.do("POST", "/api/v1/projects", map[string]any{"name": "Charts", "team_ids": []int64{web.ID}, "letters": "CH"}, 409, nil)
	alex.do("PUT", "/api/v1/teams/WEB/letters", map[string]any{"project_id": search.ID, "letters": "TOOLONG"}, 400, nil)
	alex.do("PUT", "/api/v1/teams/OPS/letters", map[string]any{"project_id": search.ID, "letters": "SR"}, 400, nil) // not a project of Ops

	// to another project: its letters, the same number; without a project: the team key
	alex.do("PATCH", "/api/v1/issues/CH-2", map[string]any{"project_id": search.ID}, 200, &got)
	if got.Identifier != "SE-2" {
		t.Fatalf("moved to another project: %q", got.Identifier)
	}
	// a branch made while it was CH-2 still means it
	if is := s.issueOfTeam(t.Context(), webTeam, "ch-2"); is == nil || is.ID != a.ID {
		t.Fatal("the old letters in a branch no longer mean the issue")
	}
	alex.do("PATCH", "/api/v1/issues/SE-2", map[string]any{"project_id": 0}, 200, &got)
	if got.Identifier != "WEB-2" {
		t.Fatalf("out of the project: %q", got.Identifier)
	}
	alex.do("PATCH", "/api/v1/issues/WEB-2", map[string]any{"project_id": checkout.ID}, 200, &got)

	// new letters for the project: the old ones stay the team's and keep opening its issues
	alex.do("PUT", "/api/v1/teams/WEB/letters", map[string]any{"project_id": checkout.ID, "letters": "CHE"}, 200, nil)
	alex.do("GET", "/api/v1/issues/CH-2", nil, 200, &got)
	if got.ID != a.ID || got.Identifier != "CHE-2" {
		t.Fatalf("old letters: %d %q", got.ID, got.Identifier)
	}
	if is := s.issueOfTeam(t.Context(), webTeam, "CH-3"); is == nil || is.ID != sub.ID {
		t.Fatal("the project's old letters in a branch no longer mean its issue")
	}
	alex.do("PUT", "/api/v1/teams/OPS/letters", map[string]any{"project_id": checkout.ID, "letters": "CH"}, 409, nil) // still Web's
	alex.do("PUT", "/api/v1/teams/WEB/letters", map[string]any{"project_id": search.ID, "letters": "CH"}, 200, nil)   // Web may use them again
	alex.do("GET", "/api/v1/issues/SE-4", nil, 200, &got)
	if got.ID != epic.ID || got.Identifier != "CH-4" {
		t.Fatalf("letters used again in the team: %q", got.Identifier)
	}

	// no letters: back to the team key
	alex.do("PUT", "/api/v1/teams/WEB/letters", map[string]any{"project_id": checkout.ID, "letters": ""}, 200, nil)
	alex.do("GET", "/api/v1/issues/CHE-2", nil, 200, &got)
	if got.Identifier != "WEB-2" {
		t.Fatalf("letters taken away: %q", got.Identifier)
	}

	// moved to another team: a new number there, the old identifiers still open it
	alex.do("PUT", "/api/v1/teams/WEB/letters", map[string]any{"project_id": checkout.ID, "letters": "CHE"}, 200, nil)
	alex.do("PATCH", "/api/v1/issues/CHE-2", map[string]any{"team_id": ops.ID}, 200, &got)
	if !strings.HasPrefix(got.Identifier, "OPS-") {
		t.Fatalf("moved: %q", got.Identifier)
	}
	for _, ref := range []string{"CH-2", "WEB-2", "CHE-2", "SE-2"} {
		var again store.Issue
		alex.do("GET", "/api/v1/issues/"+ref, nil, 200, &again)
		if again.ID != a.ID {
			t.Fatalf("%s after the move opened %d", ref, again.ID)
		}
	}
}

func TestLettersCandidates(t *testing.T) {
	for name, want := range map[string]string{
		"Checkout":                         "CH",
		"Build the new checkout for shops": "CS",
		"Tidy up the delivery pipeline":    "TDP",
		"Search index":                     "SI",
		"Payments hardening & cleanup":     "PHC",
		"2026 plans":                       "PL",
		"":                                 "",
	} {
		got := ""
		if c := lettersCandidates(name); len(c) > 0 {
			got = c[0]
		}
		if got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}
