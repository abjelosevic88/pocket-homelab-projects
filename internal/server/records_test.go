package server

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// TestRecordsContract: the pocket:records route lists the projects and
// issues of the person's teams and the time they logged, cut down to the
// allowlist: nothing of a team they are not in, never a description, a
// project's content or update, a comment, a time note, a contact's name or
// e-mail, or a web link; and the scope reaches that route only. With
// RECORDS_FIXTURE set it writes the answer there (Pocket Insights' fixture;
// invented data only).
func TestRecordsContract(t *testing.T) {
	fc := &fakeTimeCore{links: map[string][3]string{
		"pcx_records": {core.ScopeRecords, "insights", "alex@example.com"},
		"pcx_export":  {core.ScopeMoveExport, "move", "alex@example.com"},
	}}
	csrv := httptest.NewServer(fc)
	t.Cleanup(csrv.Close)
	s, h := apiServerCore(t, csrv.URL)
	alex := person(t, s, h, "alex@example.com", "Alex", "admin")
	eve := person(t, s, h, "eve@example.com", "Eve", "member")
	ctx := context.Background()

	var web, ops store.Team
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Web", "key": "web", "preset": "software"}, 201, &web)
	eve.do("POST", "/api/v1/teams", map[string]any{"name": "Ops", "key": "ops", "preset": "software"}, 201, &ops)
	var shop store.Project
	alex.do("POST", "/api/v1/projects", map[string]any{"name": "Shop relaunch", "summary": "SECRET-SUMMARY", "content": "SECRET-CONTENT the plan",
		"status": "started", "priority": 2, "lead_id": alex.user.ID, "start_date": "2026-11-02", "target_date": "2026-12-20", "team_ids": []int64{web.ID}}, 201, &shop)
	alex.do("POST", "/api/v1/projects/"+itoa64(shop.ID)+"/contacts", map[string]any{"contact_id": "c-42", "name": "SECRET-CONTACT Dana", "email": "dana@SECRET.example", "url": "https://contacts.example/SECRET"}, 201, nil)
	alex.do("POST", "/api/v1/projects/"+itoa64(shop.ID)+"/updates", map[string]any{"health": "at_risk", "body": "SECRET-UPDATE slipping"}, 201, nil)
	eve.do("POST", "/api/v1/projects", map[string]any{"name": "Eve's private project", "team_ids": []int64{ops.ID}}, 201, nil)

	var checkout, payments, footer store.Issue
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Checkout page", "description": "SECRET-DESCRIPTION card form",
		"project_id": shop.ID, "assignee_id": alex.user.ID, "priority": 1, "estimate": 3, "due_date": "2026-12-10", "labels": []string{"frontend"},
		"source_url": "https://forms.example/SECRET-SOURCE"}, 201, &checkout)
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Payment provider", "project_id": shop.ID, "state": "completed"}, 201, &payments)
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": web.ID, "title": "Footer links", "parent_id": checkout.ID, "state": "In Progress"}, 201, &footer)
	alex.do("POST", "/api/v1/issues/"+checkout.Identifier+"/relations", map[string]any{"type": "blocked_by", "issue": footer.Identifier}, 201, nil)
	alex.do("POST", "/api/v1/issues/"+checkout.Identifier+"/comments", map[string]any{"body": "SECRET-COMMENT seen on Safari"}, 201, nil)
	eve.do("POST", "/api/v1/issues", map[string]any{"team_id": ops.ID, "title": "Eve's private issue"}, 201, nil)
	for _, e := range []*store.TimeEntry{
		{IssueID: checkout.ID, UserID: alex.user.ID, SpentOn: "2026-11-24", Minutes: 90, Note: "SECRET-TIMENOTE", BeganAt: "2026-11-24T09:00:00Z", Source: "time", ExternalID: "731"},
		{IssueID: payments.ID, UserID: alex.user.ID, SpentOn: "2026-11-25", Minutes: 45},
		{IssueID: checkout.ID, UserID: eve.user.ID, SpentOn: "2026-11-25", Minutes: 30},
	} {
		if err := s.store.SaveTimeEntry(ctx, e); err != nil {
			t.Fatal(err)
		}
	}

	ins := &apiClient{t: t, h: h, token: "pcx_records"}
	code, raw := ins.raw("GET", core.RecordsPath, "", nil)
	if code != 200 {
		t.Fatalf("records: %d %s", code, raw)
	}
	body := string(raw)
	var ans core.RecordList
	if err := json.Unmarshal(raw, &ans); err != nil {
		t.Fatal(err)
	}
	if ans.Format != "pocket-records/1" || !ans.Filtered || !ans.Full || ans.Meta["schema_version"] != "1" || ans.Meta["app"] != "pocket-projects" {
		t.Fatalf("header: %s", body)
	}
	seen, count := map[string]map[string]bool{}, map[string]int{}
	byKey := map[string]map[string]any{}
	for _, c := range ans.Changes {
		if seen[c.Kind] == nil {
			seen[c.Kind] = map[string]bool{}
		}
		count[c.Kind]++
		for _, p := range core.RecordPaths(c.Record) {
			seen[c.Kind][p] = true
		}
		byKey[c.Kind+":"+c.ID] = c.Record.(map[string]any)
	}
	if count["project"] != 1 || count["issue"] != 3 || count["time_entry"] != 2 {
		t.Fatalf("counts %v: %s", count, body)
	}
	for kind, fields := range records.Contract() {
		for _, f := range fields {
			if !seen[kind][f] {
				t.Errorf("listed field %s.%s is in no record", kind, f)
			}
		}
	}
	for _, bad := range []string{"Eve's private", "SECRET", "Dana", "Safari", "card form", "the plan", "slipping", `"description"`, `"content"`, `"summary"`, `"note"`, `"email"`, `"url"`, `"source_url"`} {
		if strings.Contains(body, bad) {
			t.Errorf("%q crossed: %s", bad, body)
		}
	}
	p := byKey["project:"+itoa64(shop.ID)]
	if p["name"] != "Shop relaunch" || p["status"] != "started" || p["issues_blocked"] != float64(1) || p["minutes"] != float64(165) || p["lead_is_me"] != true {
		t.Errorf("project %v", p)
	}
	if is := byKey["issue:"+itoa64(checkout.ID)]; is["identifier"] != "WEB-1" || is["blocked_by"] != float64(1) || is["assigned_to_me"] != true || is["minutes"] != float64(120) || is["comments"] != float64(1) {
		t.Errorf("issue %v", is)
	}

	// pocket:records reaches the records route and nothing else
	for _, path := range []string{"/api/v1/export.json", core.PortablePath, "/api/v1/issues", "/api/v1/projects", "/api/v1/worklog", "/api/v1/pocket/search?q=x"} {
		if c, _ := ins.raw("GET", path, "", nil); c != 403 {
			t.Errorf("pocket:records GET %s: %d", path, c)
		}
	}
	if c, _ := ins.raw("POST", "/api/v1/issues", "application/json", []byte(`{"title":"x"}`)); c != 403 {
		t.Errorf("pocket:records POST: %d", c)
	}
	// move:export does not reach the records route (but still the export)
	exp := &apiClient{t: t, h: h, token: "pcx_export"}
	if c, _ := exp.raw("GET", core.RecordsPath, "", nil); c != 403 {
		t.Errorf("move:export reached records: %d", c)
	}
	if c, _ := exp.raw("GET", "/api/v1/export.json", "", nil); c != 200 {
		t.Errorf("move:export export: %d", c)
	}

	if path := os.Getenv("RECORDS_FIXTURE"); path != "" {
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
