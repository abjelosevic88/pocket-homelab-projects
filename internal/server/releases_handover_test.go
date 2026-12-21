package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/mail"
	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// Hand-over to user testing (an issue, or an epic with its issues), the epics
// in user testing, Engineer tested ticked by passing checks, and the testers'
// daily e-mail.
func TestReleaseHandoverAndAutoTest(t *testing.T) {
	releaseAsync = false
	defer func() { releaseAsync = true }()
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/pulls/31"):
			w.Write([]byte(`{"merged":true,"head":{"sha":"aaa"}}`))
		case strings.HasSuffix(r.URL.Path, "/pulls/32"):
			w.Write([]byte(`{"merged":true,"head":{"sha":"bbb"}}`))
		case strings.HasSuffix(r.URL.Path, "/commits/aaa/check-runs"):
			w.Write([]byte(`{"check_runs":[{"name":"test","status":"completed","conclusion":"success"},{"name":"lint","status":"completed","conclusion":"skipped"}]}`))
		case strings.HasSuffix(r.URL.Path, "/commits/bbb/check-runs"):
			w.Write([]byte(`{"check_runs":[{"name":"test","status":"completed","conclusion":"failure"}]}`))
		case strings.HasSuffix(r.URL.Path, "/status"):
			w.Write([]byte(`{"statuses":[]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer gh.Close()
	oldGH := githubAPI
	githubAPI = gh.URL
	defer func() { githubAPI = oldGH }()

	s, h := apiServer(t)
	alex := person(t, s, h, "alex@example.com", "Alex", "admin")
	marie := person(t, s, h, "marie@example.com", "Marie", "member")
	var team store.Team
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Web", "key": "WEB", "preset": "software"}, 201, &team)
	alex.do("POST", "/api/v1/teams/WEB/members", map[string]any{"user_id": marie.user.ID, "role": "member"}, 200, nil)
	alex.do("PUT", "/api/v1/teams/WEB/git-token", map[string]any{"github_token": "ghp_test"}, 200, nil)
	alex.do("PUT", "/api/v1/teams/WEB/releases/settings", map[string]any{"enabled": true, "repo": "acme/app"}, 200, nil)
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
	var epic store.Issue
	alex.do("POST", "/api/v1/issues", planned(map[string]any{"team_id": team.ID, "title": "Meetings", "is_epic": true}), 201, &epic)
	issue := func(title string, extra map[string]any) store.Issue {
		body := map[string]any{"team_id": team.ID, "title": title}
		for k, v := range extra {
			body[k] = v
		}
		var is store.Issue
		alex.do("POST", "/api/v1/issues", body, 201, &is)
		alex.do("PATCH", "/api/v1/issues/"+is.Identifier, map[string]any{"state_id": done}, 200, nil)
		return is
	}
	notes := issue("Meeting notes", map[string]any{"epic": epic.Identifier})
	var unbuilt store.Issue // still open: an epic's hand-over doesn't send it
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": team.ID, "title": "Meeting agenda", "epic": epic.Identifier}, 201, &unbuilt)
	if _, err := s.store.DB.Exec(`INSERT INTO issue_ship (issue_id, updated_at) VALUES (?, ?)`, unbuilt.ID, store.Now()); err != nil {
		t.Fatal(err) // it has release data (as a found pull request gives it)
	}
	alone := issue("Export", nil)

	// no user testers yet: nothing to hand over to
	if c := alex.status("PUT", "/api/v1/issues/"+alone.Identifier+"/release", map[string]any{"handed_over": true}); c != 400 {
		t.Fatalf("hand-over without testers: %d", c)
	}
	alex.do("PUT", "/api/v1/teams/WEB/releases/settings", map[string]any{"testers": []int64{marie.user.ID}, "test_email": true}, 200, nil)

	type view struct {
		ToTest       []shipRow            `json:"to_test"`
		Tests        map[string]*testInfo `json:"tests"`
		TestingEpics []testingEpic        `json:"testing_epics"`
	}
	get := func() view {
		var v view
		alex.do("GET", "/api/v1/teams/WEB/releases", nil, 200, &v)
		return v
	}
	if v := get(); len(v.ToTest) != 0 || len(v.TestingEpics) != 0 {
		t.Fatalf("nothing tested or handed over: %+v", v)
	}
	// the epic is handed over: its issue waits for Marie without an engineer test
	alex.do("PUT", "/api/v1/issues/"+epic.Identifier+"/release", map[string]any{"handed_over": true}, 200, nil)
	v := get()
	if len(v.ToTest) != 1 || v.ToTest[0].ID != notes.ID || v.ToTest[0].HandedFrom != "epic" || v.ToTest[0].TestedAt != nil {
		t.Fatalf("handed over with its epic: %+v", v.ToTest)
	}
	if len(v.TestingEpics) != 1 || v.TestingEpics[0].Identifier != epic.Identifier || v.TestingEpics[0].Waiting != 1 {
		t.Fatalf("epics in user testing: %+v", v.TestingEpics)
	}
	var withEpics struct {
		Epics []struct {
			Identifier   string `json:"identifier"`
			Done, Open   int
			HandedOverAt *string `json:"handed_over_at"`
		} `json:"epics"`
	}
	alex.do("GET", "/api/v1/teams/WEB/releases", nil, 200, &withEpics)
	if len(withEpics.Epics) != 1 || withEpics.Epics[0].Done != 1 || withEpics.Epics[0].HandedOverAt == nil {
		t.Fatalf("epic counts for the hand-over dialog: %+v", withEpics.Epics)
	}
	// an issue on its own
	alex.do("PUT", "/api/v1/issues/"+alone.Identifier+"/release", map[string]any{"handed_over": true}, 200, nil)
	if v := get(); len(v.ToTest) != 2 || v.Tests[itoa(alone.ID)] == nil || !v.Tests[itoa(alone.ID)].NotStarted || v.Tests[itoa(alone.ID)].Day != 0 {
		t.Fatalf("handed over issue: its days wait for the engineer test: %+v", v.Tests[itoa(alone.ID)])
	}
	// the engineer tests it: now its days count
	alex.do("PUT", "/api/v1/issues/"+alone.Identifier+"/release", map[string]any{"tested": true}, 200, nil)
	if ti := get().Tests[itoa(alone.ID)]; ti == nil || ti.NotStarted || ti.Day != 1 {
		t.Fatalf("after the engineer test: %+v", ti)
	}
	alex.do("PUT", "/api/v1/issues/"+alone.Identifier+"/release", map[string]any{"tested": false}, 200, nil)
	// Marie tests the epic's issue: the epic is out of user testing
	marie.do("PUT", "/api/v1/issues/"+notes.Identifier+"/release", map[string]any{"user_tested": true}, 200, nil)
	if v := get(); len(v.TestingEpics) != 0 || len(v.ToTest) != 1 {
		t.Fatalf("after Marie's test: %+v", v)
	}
	// taking it back
	alex.do("PUT", "/api/v1/issues/"+alone.Identifier+"/release", map[string]any{"handed_over": false}, 200, nil)
	if v := get(); len(v.ToTest) != 0 {
		t.Fatalf("taken back: %+v", v.ToTest)
	}

	// Engineer tested by passing checks (when the team wants it)
	passing := issue("Search", nil)
	failing := issue("Upload", nil)
	for _, l := range []struct {
		is store.Issue
		n  string
	}{{passing, "31"}, {failing, "32"}} {
		if c := alex.status("POST", "/api/v1/issues/"+l.is.Identifier+"/pull-requests", map[string]any{"url": "https://github.com/acme/app/pull/" + l.n}); c >= 300 {
			t.Fatalf("link PR: %d", c)
		}
	}
	if _, err := s.store.DB.Exec(`UPDATE attachments SET state = 'merged' WHERE kind = 'pull_request'`); err != nil {
		t.Fatal(err)
	}
	s.autoTest(context.Background(), &team, 10)
	var n int
	_ = s.store.DB.QueryRow(`SELECT COUNT(1) FROM issue_ship WHERE tested_at IS NOT NULL`).Scan(&n)
	if n != 0 {
		t.Fatal("ticked tested while the team didn't ask for it")
	}
	alex.do("PUT", "/api/v1/teams/WEB/releases/settings", map[string]any{"auto_tested": true}, 200, nil)
	s.autoTest(context.Background(), &team, 10)
	var ci string
	var by *int64
	if err := s.store.DB.QueryRow(`SELECT tested_ci, tested_by FROM issue_ship WHERE issue_id = ? AND tested_at IS NOT NULL`, passing.ID).Scan(&ci, &by); err != nil || ci != "checks" || by != nil {
		t.Fatalf("passing checks: %q %v %v", ci, by, err)
	}
	_ = s.store.DB.QueryRow(`SELECT COUNT(1) FROM issue_ship WHERE issue_id = ? AND tested_at IS NOT NULL`, failing.ID).Scan(&n)
	if n != 0 {
		t.Fatal("a failed check ticked tested")
	}
	// it now waits for Marie's test like any engineer-tested issue
	if v := get(); len(v.ToTest) != 1 || v.ToTest[0].ID != passing.ID || v.ToTest[0].TestedCI != "checks" {
		t.Fatalf("auto-tested waits for the user test: %+v", v.ToTest)
	}

	// the daily e-mail: what's due by tomorrow first, with links
	st := s.releaseSettingsOf(context.Background(), team.ID)
	rows, _ := s.shipRows(context.Background(), team.ID, 0)
	old := testNow
	testNow = func() time.Time { return time.Now().AddDate(0, 0, 6) }
	defer func() { testNow = old }()
	subject, body := s.testDigestMail(st, &team, []*shipRow{rows[passing.ID]}, "https://p.example", "https://p.example/team/WEB/releases?view=test", time.Now())
	if !strings.Contains(subject, "test 1 by tomorrow") || !strings.Contains(body, "Test these by tomorrow:\n- "+passing.Identifier) || !strings.Contains(body, "https://p.example/issue/"+passing.Identifier) {
		t.Fatalf("digest mail: %q\n%s", subject, body)
	}
	msg := string(mail.Message("Pocket Projects <p@example.com>", "marie@example.com", "Web: tëst", "a\nb", time.Now()))
	if !strings.Contains(msg, "Subject: =?utf-8?q?Web:_t=C3=ABst?=") || !strings.HasSuffix(msg, "\r\n\r\na\r\nb") {
		t.Fatalf("message: %q", msg)
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
