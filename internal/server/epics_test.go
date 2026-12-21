package server

import (
	"testing"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

type epicDetail struct {
	store.Issue
	Parent     *store.IssueRef `json:"parent"`
	Epic       *store.IssueRef `json:"epic"`
	EpicIssues []store.Issue   `json:"epic_issues"`
	SubIssues  []store.Issue   `json:"sub_issues"`
}

// An epic holds issues of its team; making an issue an epic brings its
// sub-issues in, and turning it back makes them sub-issues again.
func TestEpics(t *testing.T) {
	s, h := apiServer(t)
	alex := person(t, s, h, "alex@example.com", "Alex", "admin")
	var web, ops store.Team
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Web", "key": "WEB", "preset": "software"}, 201, &web)
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Ops", "key": "OPS", "preset": "software"}, 201, &ops)

	var epic store.Issue
	alex.do("POST", "/api/v1/issues", planned(map[string]any{"team_id": web.ID, "title": "Checkout v2", "is_epic": true}), 201, &epic)
	if !epic.IsEpic {
		t.Fatal("not an epic")
	}
	var a, b store.Issue
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Card form", "epic_id": epic.Identifier}, 201, &a)
	if a.EpicID == nil || *a.EpicID != epic.ID || a.EpicIdentifier != epic.Identifier || a.EpicTitle != "Checkout v2" {
		t.Fatalf("issue not in the epic: %+v", a)
	}
	// "parent" an epic (Pocket AI's habit) = into the epic, not a sub-issue
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Receipt mail", "parent_id": epic.ID}, 201, &b)
	if b.ParentID != nil || b.EpicID == nil {
		t.Fatalf("parent epic: parent %v epic %v", b.ParentID, b.EpicID)
	}
	// a sub-issue under an epic's issue stays a sub-issue
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Card icons", "parent_id": a.ID}, 201, nil)

	var d epicDetail
	alex.do("GET", "/api/v1/issues/"+epic.Identifier, nil, 200, &d)
	if len(d.EpicIssues) != 2 || d.EpicTotal != 2 || d.EpicDone != 0 {
		t.Fatalf("epic issues: %d total %d", len(d.EpicIssues), d.EpicTotal)
	}
	alex.do("PATCH", "/api/v1/issues/"+a.Identifier, map[string]any{"state": "completed"}, 200, nil)
	alex.do("GET", "/api/v1/issues/"+epic.Identifier, nil, 200, &d)
	if d.EpicDone != 1 {
		t.Fatalf("done: %d", d.EpicDone)
	}
	var one epicDetail
	alex.do("GET", "/api/v1/issues/"+a.Identifier, nil, 200, &one)
	if one.Epic == nil || one.Epic.Identifier != epic.Identifier {
		t.Fatal("issue page has no epic")
	}

	// lists: by epic, none, only epics
	var list struct {
		Issues []store.Issue `json:"issues"`
		Total  int           `json:"total"`
	}
	alex.do("GET", "/api/v1/issues?epic="+epic.Identifier, nil, 200, &list)
	if list.Total != 2 {
		t.Fatalf("epic filter: %d", list.Total)
	}
	alex.do("GET", "/api/v1/issues?team=WEB&epic=none", nil, 200, &list)
	if list.Total != 2 { // the epic itself and Card icons
		t.Fatalf("no epic: %d", list.Total)
	}
	alex.do("GET", "/api/v1/issues?kind=epic", nil, 200, &list)
	if list.Total != 1 || list.Issues[0].ID != epic.ID {
		t.Fatalf("only epics: %d", list.Total)
	}
	var boot struct {
		Epics []store.EpicRef `json:"epics"`
	}
	alex.do("GET", "/api/v1/bootstrap", nil, 200, &boot)
	if len(boot.Epics) != 1 || boot.Epics[0].Total != 2 || boot.Epics[0].Done != 1 {
		t.Fatalf("bootstrap epics: %+v", boot.Epics)
	}

	// rules
	var other store.Issue
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": ops.ID, "title": "Deploy"}, 201, &other)
	alex.do("PATCH", "/api/v1/issues/"+other.Identifier, map[string]any{"epic_id": epic.ID}, 400, nil)  // another team
	alex.do("PATCH", "/api/v1/issues/"+b.Identifier, map[string]any{"epic_id": a.Identifier}, 400, nil) // not an epic
	var second store.Issue
	alex.do("POST", "/api/v1/issues", planned(map[string]any{"team_id": web.ID, "title": "Payments", "is_epic": true}), 201, &second)
	alex.do("PATCH", "/api/v1/issues/"+second.Identifier, map[string]any{"epic_id": epic.ID}, 400, nil) // no epics in epics
	alex.do("PATCH", "/api/v1/issues/"+b.Identifier, map[string]any{"epic": "none"}, 200, nil)
	alex.do("GET", "/api/v1/issues/"+b.Identifier, nil, 200, &one)
	if one.EpicID != nil {
		t.Fatal("still in the epic")
	}
	// moving an issue to another team takes it out of its epic
	alex.do("PATCH", "/api/v1/issues/"+a.Identifier, map[string]any{"team_id": ops.ID}, 200, &one)
	if one.EpicID != nil {
		t.Fatal("moved issue kept its epic")
	}

	// a parent with sub-issues becomes an epic: its sub-issues are now the epic's issues
	var parent store.Issue
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Search"}, 201, &parent)
	for _, title := range []string{"Index", "Results page"} {
		alex.do("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": title, "parent_id": parent.ID}, 201, nil)
	}
	alex.do("PATCH", "/api/v1/issues/"+parent.Identifier, planned(map[string]any{"is_epic": true}), 200, nil)
	alex.do("GET", "/api/v1/issues/"+parent.Identifier, nil, 200, &d)
	if len(d.SubIssues) != 0 || len(d.EpicIssues) != 2 {
		t.Fatalf("after becoming an epic: %d sub-issues, %d epic issues", len(d.SubIssues), len(d.EpicIssues))
	}
	// and back: they are its sub-issues again
	alex.do("PATCH", "/api/v1/issues/"+parent.Identifier, map[string]any{"is_epic": false}, 200, nil)
	alex.do("GET", "/api/v1/issues/"+parent.Identifier, nil, 200, &d)
	if len(d.SubIssues) != 2 || len(d.EpicIssues) != 0 || d.IsEpic {
		t.Fatalf("after turning back: %d sub-issues, %d epic issues", len(d.SubIssues), len(d.EpicIssues))
	}
	// an epic is no one's sub-issue
	alex.do("PATCH", "/api/v1/issues/"+second.Identifier, map[string]any{"parent_id": parent.ID}, 400, nil)
}
