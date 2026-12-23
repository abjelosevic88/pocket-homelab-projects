package server

import (
	"strings"
	"testing"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// An epic's letters stand in front of its issues' numbers instead of the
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

	var plain, epic, a, sub store.Issue
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Loose end"}, 201, &plain)
	alex.do("POST", "/api/v1/issues", planned(map[string]any{"team_id": web.ID, "title": "Checkout", "is_epic": true, "letters": "ch"}), 201, &epic)
	if epic.Letters != "CH" || epic.Identifier != "CH-2" {
		t.Fatalf("new epic: letters %q identifier %q", epic.Letters, epic.Identifier)
	}
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Inbox", "epic_id": epic.ID}, 201, &a)
	if a.Identifier != "CH-3" || a.EpicIdentifier != "CH-2" || a.Letters != "" {
		t.Fatalf("issue in the epic: %q in %q (letters %q)", a.Identifier, a.EpicIdentifier, a.Letters)
	}
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Inbox icons", "parent_id": a.ID}, 201, &sub)
	if sub.Identifier != "CH-4" {
		t.Fatalf("sub-issue of an epic's issue: %q", sub.Identifier)
	}
	if plain.Identifier != "WEB-1" {
		t.Fatalf("issue outside: %q", plain.Identifier)
	}

	// every way to write it opens it: the team key, the letters, any case
	var got store.Issue
	for _, ref := range []string{"CH-3", "WEB-3", "ch-3"} {
		alex.do("GET", "/api/v1/issues/"+ref, nil, 200, &got)
		if got.ID != a.ID || got.Identifier != "CH-3" {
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
	alex.do("GET", "/api/v1/issues?q=CH-3", nil, 200, &list)
	if list.Total != 1 || list.Issues[0].ID != a.ID {
		t.Fatalf("search by identifier: %d", list.Total)
	}
	alex.do("GET", "/api/v1/issues?team=WEB&q=ch", nil, 200, &list) // the search index knows the letters
	if list.Total != 3 {
		t.Fatalf("search by letters: %d", list.Total)
	}

	// the team says its letters (links in text, the agents' workspace check)
	var teams []store.Team
	alex.do("GET", "/api/v1/teams", nil, 200, &teams)
	for _, tm := range teams {
		if tm.Key == "WEB" && (len(tm.Letters) != 1 || tm.Letters[0].Letters != "CH" || tm.Letters[0].EpicID == nil || *tm.Letters[0].EpicID != epic.ID) {
			t.Fatalf("team letters: %+v", tm.Letters)
		}
	}
	webTeam, _ := s.store.GetTeam(t.Context(), web.ID)
	if ids := s.teamIdents(webTeam, "ch-3-inbox fixes WEB-1 and OPS-9 and XX-2"); strings.Join(ids, ",") != "CH-3,WEB-1" {
		t.Fatalf("identifiers in a branch and a message: %v", ids)
	}
	// in a branch or a pull request, letters count only for an issue that goes by them:
	// "ch-1" is not issue 1 just because the team has letters CH
	if is := s.issueOfTeam(t.Context(), webTeam, "CH-3"); is == nil || is.ID != a.ID {
		t.Fatal("ch-3 in a branch is not the epic's issue")
	}
	if is := s.issueOfTeam(t.Context(), webTeam, "WEB-3"); is == nil || is.ID != a.ID {
		t.Fatal("web-3 in a branch is not the issue")
	}
	if is := s.issueOfTeam(t.Context(), webTeam, "CH-1"); is != nil {
		t.Fatalf("ch-1 in a branch became %s", is.Identifier)
	}

	// letters are one team's: nobody else's letters, nobody's key
	var other, second store.Issue
	var e struct {
		Error string `json:"error"`
	}
	alex.do("POST", "/api/v1/issues", planned(map[string]any{"team_id": ops.ID, "title": "Checkout", "is_epic": true, "letters": "CH"}), 409, &e)
	if !strings.Contains(e.Error, "another team") || !strings.Contains(e.Error, "is free") {
		t.Fatalf("taken by another team: %q", e.Error)
	}
	alex.do("POST", "/api/v1/issues", planned(map[string]any{"team_id": ops.ID, "title": "Checkout", "is_epic": true, "letters": "WEB"}), 409, &e)
	alex.do("POST", "/api/v1/issues", planned(map[string]any{"team_id": ops.ID, "title": "Checkout", "is_epic": true}), 201, &other)
	if other.Identifier != "OPS-1" || other.Letters != "" {
		t.Fatalf("epic without letters: %q", other.Identifier)
	}
	alex.do("PATCH", "/api/v1/issues/"+other.Identifier, map[string]any{"letters": "CH"}, 409, nil)
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Company", "key": "CH", "preset": "software"}, 400, nil)
	alex.do("PATCH", "/api/v1/teams/OPS", map[string]any{"key": "CH"}, 400, nil)
	alex.do("POST", "/api/v1/issues", planned(map[string]any{"team_id": web.ID, "title": "Second", "is_epic": true, "letters": "CH"}), 409, &e)
	if !strings.Contains(e.Error, "the epic Checkout") {
		t.Fatalf("taken in the same team: %q", e.Error)
	}
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Not an epic", "letters": "NE"}, 400, nil)
	alex.do("PATCH", "/api/v1/issues/"+plain.Identifier, map[string]any{"letters": "NE"}, 400, nil)
	alex.do("PATCH", "/api/v1/issues/"+epic.Identifier, map[string]any{"letters": "TOOLONG"}, 400, nil)

	// a project's letters, for this team: its issues outside a lettered epic
	var p store.Project
	alex.do("POST", "/api/v1/projects", map[string]any{"name": "Workflows", "team_ids": []int64{web.ID, ops.ID}, "status": "started"}, 201, &p)
	alex.do("PUT", "/api/v1/teams/WEB/letters", map[string]any{"project_id": p.ID, "letters": "WF"}, 200, nil)
	alex.do("PATCH", "/api/v1/issues/"+plain.Identifier, map[string]any{"project_id": p.ID}, 200, &got)
	if got.Identifier != "WF-1" {
		t.Fatalf("issue of a project with letters: %q", got.Identifier)
	}
	alex.do("PATCH", "/api/v1/issues/CH-3", map[string]any{"project_id": p.ID}, 200, &got)
	if got.Identifier != "CH-3" {
		t.Fatalf("the epic's letters come first: %q", got.Identifier)
	}
	var opsIssue store.Issue
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": ops.ID, "title": "Theirs", "project_id": p.ID}, 201, &opsIssue)
	if opsIssue.Identifier != "OPS-2" { // WF is Web's name for the project
		t.Fatalf("the other team's issue of the project: %q", opsIssue.Identifier)
	}

	// out of the epic: its project's letters, the same number; the sub-issue goes with it
	alex.do("PATCH", "/api/v1/issues/CH-3", map[string]any{"epic_id": "none"}, 200, &got)
	if got.Identifier != "WF-3" {
		t.Fatalf("out of the epic: %q", got.Identifier)
	}
	alex.do("GET", "/api/v1/issues/CH-4", nil, 200, &got)
	if got.ID != sub.ID || got.Identifier != "WEB-4" {
		t.Fatalf("sub-issue after its parent left: %q", got.Identifier)
	}
	// a branch made while it was CH-3, or CH-4 for the sub-issue, still means them
	if is := s.issueOfTeam(t.Context(), webTeam, "ch-3"); is == nil || is.ID != a.ID {
		t.Fatal("the old letters in a branch no longer mean the issue")
	}
	if is := s.issueOfTeam(t.Context(), webTeam, "ch-4"); is == nil || is.ID != sub.ID {
		t.Fatal("the old letters in a branch no longer mean the sub-issue")
	}
	alex.do("PATCH", "/api/v1/issues/WF-3", map[string]any{"epic_id": epic.ID}, 200, &got)

	// new letters for the epic: the old ones stay the team's and keep opening its issues
	alex.do("PATCH", "/api/v1/issues/CH-2", map[string]any{"letters": "CHE"}, 200, &got)
	if got.Identifier != "CHE-2" || got.Letters != "CHE" {
		t.Fatalf("renamed: %q %q", got.Identifier, got.Letters)
	}
	alex.do("GET", "/api/v1/issues/CH-3", nil, 200, &got)
	if got.ID != a.ID || got.Identifier != "CHE-3" {
		t.Fatalf("old letters: %d %q", got.ID, got.Identifier)
	}
	if is := s.issueOfTeam(t.Context(), webTeam, "CH-2"); is == nil || is.ID != epic.ID {
		t.Fatal("the epic's old letters in a branch no longer mean it")
	}
	alex.do("POST", "/api/v1/issues", planned(map[string]any{"team_id": ops.ID, "title": "Checkout", "is_epic": true, "letters": "CH"}), 409, nil) // still Web's
	alex.do("POST", "/api/v1/issues", planned(map[string]any{"team_id": web.ID, "title": "Second", "is_epic": true, "letters": "CH", "project_id": p.ID}), 201, &second)
	if second.Identifier != "CH-"+itoa(second.Number) {
		t.Fatalf("letters used again in the team: %q", second.Identifier)
	}

	// no letters: back to the project's or the team key
	alex.do("PUT", "/api/v1/teams/WEB/letters", map[string]any{"epic": "CHE-2", "letters": ""}, 200, nil)
	alex.do("GET", "/api/v1/issues/CHE-3", nil, 200, &got)
	if got.Identifier != "WF-3" {
		t.Fatalf("letters taken away: %q", got.Identifier)
	}
	alex.do("PUT", "/api/v1/teams/WEB/letters", map[string]any{"project_id": p.ID, "letters": ""}, 200, nil)
	alex.do("GET", "/api/v1/issues/WF-3", nil, 200, &got)
	if got.Identifier != "WEB-3" {
		t.Fatalf("project letters taken away: %q", got.Identifier)
	}

	// moved to another team: a new number there, the old identifiers still open it
	alex.do("PATCH", "/api/v1/issues/"+second.Identifier, map[string]any{"letters": ""}, 200, nil)
	alex.do("PATCH", "/api/v1/issues/CHE-2", map[string]any{"letters": "CH"}, 200, nil)
	alex.do("PATCH", "/api/v1/issues/CH-3", map[string]any{"team_id": ops.ID}, 200, &got)
	if !strings.HasPrefix(got.Identifier, "OPS-") {
		t.Fatalf("moved: %q", got.Identifier)
	}
	for _, ref := range []string{"CH-3", "WEB-3", "CHE-3"} {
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
