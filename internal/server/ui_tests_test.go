package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

func TestBuildRefText(t *testing.T) {
	got := buildRefText(refText{
		Identifier: "WEB-7", Title: "Declined  questions\nstay", State: "In Review", Labels: []string{"Bug", "Questions"},
		Description: "Declined questions should disappear.\n\n![shot](https://files.example/a.png)\n<img src=\"data:image/png;base64,AAAA\">\n\n- [ ] gone after the next update\n\n\n\nSee data:image/png;base64,QUJDRA== too.",
		Subs:        []refSub{{Identifier: "WEB-8", Title: "Hide them", State: "Done", Done: true}, {Identifier: "WEB-9", Title: "Tell the user", State: "Todo"}},
		Epic:        &refEpic{Identifier: "WEB-1", Title: "Questions", DoneWhen: "Nobody sees a question they declined."},
		PRs:         []refPR{{Title: "Hide declined questions", URL: "https://github.com/acme/web/pull/12", Branch: "web-7-declined", State: "open", Body: "Filters them out.\n![x](y.png)"}, {Title: "Draft one", State: "draft"}},
	})
	for _, want := range []string{
		"# WEB-7 Declined questions stay\n", "State: In Review · Labels: Bug, Questions\n",
		"## Description\nDeclined questions should disappear.\n\n- [ ] gone after the next update\n\nSee  too.\n",
		"## Sub-issues\n- [x] WEB-8 Hide them (Done)\n- [ ] WEB-9 Tell the user (Todo)\n",
		"## Epic\nWEB-1 Questions\nDone when: Nobody sees a question they declined.\n",
		"## Open pull requests\n- Hide declined questions (branch `web-7-declined`) https://github.com/acme/web/pull/12\n\nFilters them out.\n",
		"- Draft one (draft)\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	for _, not := range []string{"![", "<img", "base64", "a.png"} {
		if strings.Contains(got, not) {
			t.Errorf("pictures must go, found %q in:\n%s", not, got)
		}
	}
	if i, j := strings.Index(got, "## Description"), strings.Index(got, "## Sub-issues"); i < 0 || j < i {
		t.Errorf("order: description %d, sub-issues %d", i, j)
	}

	// an epic says its own Done when; nothing empty is written
	epic := buildRefText(refText{Identifier: "WEB-1", Title: "Questions", DoneWhen: "All of it works."})
	if epic != "# WEB-1 Questions\n\n## Done when\nAll of it works.\n" {
		t.Errorf("epic: %q", epic)
	}

	// never more than 60 KB, cut on a character and with the rest kept
	long := buildRefText(refText{Identifier: "WEB-7", Title: "Big", Description: strings.Repeat("žšč ", 40000),
		Subs: []refSub{{Identifier: "WEB-8", Title: "Part"}}})
	if len(long) > 60<<10 {
		t.Fatalf("too long: %d", len(long))
	}
	if !strings.Contains(long, "…(cut)") || !strings.Contains(long, "- [ ] WEB-8 Part") || !strings.HasPrefix(long, "# WEB-7 Big\n") {
		t.Errorf("cut text lost its parts: …%q", long[len(long)-200:])
	}
	if strings.ContainsRune(long, '\uFFFD') {
		t.Error("cut inside a character")
	}
}

func TestUITestComment(t *testing.T) {
	result := `{"v":1,"outcome":"look","label":"Needs a look","reason":"1 of 4 checks could not be confirmed","deployed":true,
		"summary":["Declined questions are hidden","Ask @ben about the rest"],
		"criteria":[{"text":"Declined questions disappear","verdict":"met"},{"text":"The count updates","verdict":"not_met","notes":"still says 4"},{"text":"E-mail is sent","verdict":"unchecked","notes":"no mailbox"}],
		"screens":[{"title":"Questions page","verdict":"ok","image":"a.png"},{"title":"Usage","verdict":"problem","notes":"chart is empty"},{"title":"Settings","verdict":"unsure"}],
		"unexpected":["/usage changed and nothing in the change explains it"],"counts":{"pages":18},"new_field":{"x":1},
		"headline":"Works, but one count is off","look":["The count still says 4"],"not_covered":["What the e-mail says"]}`
	run := &store.UITest{Branch: "web-7-declined", SHA: "abc1234def", Status: "ok", Outcome: "look", Label: "Needs a look", Reason: "1 of 4 checks could not be confirmed", Result: json.RawMessage(result)}
	got := uiTestComment(run, "https://projects.example/api/v1/issues/WEB-7/deploy/7/report")
	want := "**UI test: Needs a look** · `web-7-declined` · abc1234\n\n" +
		"1 of 4 checks could not be confirmed\n\n" +
		"Works, but one count is off\n\n" +
		"**To look at**\n- The count still says 4\n\n" +
		"**What changed**\n- Declined questions are hidden\n- Ask @\u200bben about the rest\n\n" +
		"**Checks (✓ met · ✗ not met · ? not checked)**\n- ✓ Declined questions disappear\n- ✗ The count updates — still says 4\n- ? E-mail is sent — no mailbox\n\n" +
		"**Screens to look at**\n- Usage (problem): chart is empty\n- Settings (not sure)\n\n" +
		"**Unexpected changes**\n- /usage changed and nothing in the change explains it\n\n" +
		"**Not shown by the test**\n- What the e-mail says\n\n" +
		"[Open the report](https://projects.example/api/v1/issues/WEB-7/deploy/7/report)"
	if got != want {
		t.Errorf("comment:\n%s\n\nwant:\n%s", got, want)
	}

	// an older Pocket AI says only ok / failed
	old := uiTestComment(&store.UITest{Branch: "b", Status: "failed", Reason: "exit status 1"}, "https://x/report")
	if old != "**UI test: Failed** · `b`\n\nexit status 1\n\n[Open the report](https://x/report)" {
		t.Errorf("old: %q", old)
	}
	if got := uiTestComment(&store.UITest{Branch: "b", Status: "ok"}, ""); got != "**UI test: Passed** · `b`" {
		t.Errorf("passed: %q", got)
	}
	// parts of an unexpected shape are skipped, the rest is kept
	odd := uiTestComment(&store.UITest{Branch: "b", Status: "ok", Outcome: "passed", Result: json.RawMessage(`{"summary":"not a list","criteria":[{"text":"Works","verdict":"met"}]}`)}, "")
	if !strings.Contains(odd, "- ✓ Works") || strings.Contains(odd, "What changed") {
		t.Errorf("odd: %q", odd)
	}
}

func TestUITestLabel(t *testing.T) {
	for _, c := range []struct {
		t    store.UITest
		want string
	}{
		{store.UITest{Branch: "b", Status: "ok", Outcome: "passed"}, "UI test passed · b"},
		{store.UITest{Branch: "b", Status: "ok", Outcome: "look"}, "UI test needs a look · b"},
		{store.UITest{Branch: "b", Status: "failed", Outcome: "failed"}, "UI test failed · b"},
		{store.UITest{Branch: "b", Status: "ok", Outcome: "skipped"}, "UI test not run · b"},
		{store.UITest{Branch: "b", Status: "ok"}, "UI test passed · b"},
		{store.UITest{Branch: "b", Status: "failed"}, "UI test failed · b"},
		{store.UITest{Branch: "b", Status: "ok", Outcome: "skipped", Auto: true}, "UI test not run by itself: needs a deploy — start it from the issue"},
	} {
		if got := uiTestLabel(&c.t); got != c.want {
			t.Errorf("%+v: %q, want %q", c.t, got, c.want)
		}
	}
}

func TestReportPass(t *testing.T) {
	secret, other := []byte("0123456789abcdef0123456789abcdef"), []byte("another-secret-another-secret-00")
	now := time.Date(2026, 12, 17, 10, 20, 0, 0, time.UTC)
	until := reportPassUntil(now)
	if until != time.Date(2026, 12, 18, 11, 0, 0, 0, time.UTC) {
		t.Fatalf("until: %v", until)
	}
	pass := signReport(secret, 5, 7, until)
	if strings.ContainsAny(pass, "/+=?#") {
		t.Fatalf("the pass must fit in an address: %q", pass)
	}
	if id, dep, ok := openReportPass(secret, pass, now); !ok || id != 5 || dep != 7 {
		t.Fatalf("open: %d %d %v", id, dep, ok)
	}
	if _, _, ok := openReportPass(secret, pass, now.Add(24*time.Hour)); !ok {
		t.Error("a pass is good for a day")
	}
	if _, _, ok := openReportPass(secret, pass, until); ok {
		t.Error("a pass runs out")
	}
	if _, _, ok := openReportPass(other, pass, now); ok {
		t.Error("another server's pass must not open")
	}
	parts := strings.Split(pass, ".")
	for name, bad := range map[string]string{
		"other run":      strings.Join([]string{"5", "8", parts[2], parts[3]}, "."),
		"other test":     strings.Join([]string{"6", "7", parts[2], parts[3]}, "."),
		"later":          strings.Join([]string{"5", "7", "99999999999", parts[3]}, "."),
		"cut signature":  strings.Join([]string{"5", "7", parts[2], parts[3][:10]}, "."),
		"no signature":   strings.Join(parts[:3], "."),
		"empty":          "",
		"not numbers":    "a.b.c.d",
		"extra part":     pass + ".x",
		"negative ids":   "-5.7." + parts[2] + "." + parts[3],
		"signature only": parts[3],
	} {
		if _, _, ok := openReportPass(secret, bad, now); ok {
			t.Errorf("%s: a changed pass opened: %q", name, bad)
		}
	}

	for p, ok := range map[string]bool{
		"": true, "index.html": true, "visual/desktop-light/step-1.after.png": true, "a..b/c.png": true, "logs/run 1.txt": true,
		"..": false, "../secret": false, "a/../../b": false, "a/..": false, "/etc/passwd": false, `a\..\b`: false, "a\x00b": false,
		strings.Repeat("a", 1025): false,
	} {
		if _, got := cleanReportPath(p); got != ok {
			t.Errorf("path %q: allowed %v, want %v", p, got, ok)
		}
	}
}

// testMachineAI is a made-up Pocket AI with one deploy slot for the UI test tests.
type testMachineAI struct {
	mu      sync.Mutex
	started []map[string]any
	deploys map[int64]map[string]any // id → what GET answers
	files   map[string]string        // "id/path" → content
	busy    bool                     // POST answers 409
	noTest  bool                     // the project has no UI test set up
	srv     *httptest.Server
}

func newTestMachineAI(t *testing.T) *testMachineAI {
	f := &testMachineAI{deploys: map[int64]map[string]any{}, files: map[string]string{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		var id int64
		var rest string
		fmt.Sscanf(strings.TrimPrefix(r.URL.Path, "/api/v1/link/deploys/"), "%d%s", &id, &rest)
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v1/link/deploy":
			test := `["uitest \"$POCKET_BRANCH\""]`
			if f.noTest {
				test = `[]`
			}
			latest := "null"
			if d := f.deploys[int64(len(f.started))]; d != nil {
				b, _ := json.Marshal(d)
				latest = string(b)
			}
			w.Write([]byte(`{"configured":true,"host_name":"staging","config":{"host_id":3,"run":["deploy"],"test":` + test + `},"branches":[],"latest":` + latest + `,"current":null,"live":{"live":false}}`))
		case r.Method == "POST" && r.URL.Path == "/api/v1/link/deploys":
			if f.busy {
				w.WriteHeader(409)
				w.Write([]byte(`{"error":"WEB-9 is being deployed right now; try again when it is done"}`))
				return
			}
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			f.started = append(f.started, body)
			n := int64(len(f.started))
			d := map[string]any{"id": n, "branch": body["branch"], "sha": "abc1234def5678", "ref": body["ref"], "status": "running", "test": body["test"], "host_name": "staging",
				"started_at": time.Now().UTC().Format(time.RFC3339), "mine": true}
			f.deploys[n] = d
			json.NewEncoder(w).Encode(d)
		case r.Method == "GET" && id > 0 && rest == "/file":
			body, ok := f.files[fmt.Sprintf("%d/%s", id, r.URL.Query().Get("path"))]
			if !ok {
				w.WriteHeader(404)
				w.Write([]byte(`{"error":"no such file"}`))
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if strings.HasSuffix(r.URL.Query().Get("path"), ".png") {
				w.Header().Set("Content-Type", "image/png")
			}
			w.Write([]byte(body))
		case r.Method == "GET" && id > 0 && rest == "":
			d, ok := f.deploys[id]
			if !ok {
				w.WriteHeader(404)
				return
			}
			json.NewEncoder(w).Encode(d)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

// finish ends a run with what Pocket AI would say.
func (f *testMachineAI) finish(id int64, status string, more map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d := f.deploys[id]
	d["status"], d["finished_at"] = status, time.Now().UTC().Format(time.RFC3339)
	for k, v := range more {
		d[k] = v
	}
}

func (f *testMachineAI) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.started)
}

// waitFor polls until ok (the watcher works in the background).
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func uiTestTeam(t *testing.T) (*Server, http.Handler, *apiClient, *apiClient, *testMachineAI) {
	t.Helper()
	s, h := apiServer(t)
	s.uiPoll = 15 * time.Millisecond
	alex := person(t, s, h, "alex@example.com", "Alex", "admin")
	ben := person(t, s, h, "ben@example.com", "Ben", "member")
	var team store.Team
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Web", "key": "web", "preset": "software"}, 201, &team)
	alex.do("POST", "/api/v1/teams/WEB/members", map[string]any{"user_id": ben.user.ID, "role": "member"}, 200, nil)
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": team.ID, "title": "Fix login", "description": "Login fails on Safari.\n\n![shot](https://files.example/a.png)"}, 201, nil)
	ai := newTestMachineAI(t)
	connectAI(t, s, alex.user.ID, ai.srv.URL)
	connectAI(t, s, ben.user.ID, ai.srv.URL)
	alex.do("PUT", "/api/v1/teams/WEB/ai", map[string]any{"cwd": "/work/web", "host_id": 3}, 200, nil)
	return s, h, alex, ben, ai
}

type deployAnswer struct {
	UITest *struct {
		store.UITest
		Verdict   string `json:"verdict"`
		ReportURL string `json:"report_url"`
	} `json:"ui_test"`
	UITests []struct {
		store.UITest
		Verdict string `json:"verdict"`
	} `json:"ui_tests"`
}

// noResult: a run in the list comes without what it found.
func noResult(r json.RawMessage) bool { return len(r) == 0 || string(r) == "null" }

func uiTestComments(t *testing.T, c *apiClient, ident string) []store.Comment {
	t.Helper()
	var list []store.Comment
	c.do("GET", "/api/v1/issues/"+ident+"/comments", nil, 200, &list)
	var out []store.Comment
	for _, x := range list {
		if strings.HasPrefix(x.Body, "**UI test:") {
			out = append(out, x)
		}
	}
	return out
}

func uiTestHistory(t *testing.T, c *apiClient, ident string) []store.History {
	t.Helper()
	var list, out []store.History
	c.do("GET", "/api/v1/issues/"+ident+"/history", nil, 200, &list)
	for _, x := range list {
		if x.Field == "ui_test" {
			out = append(out, x)
		}
	}
	return out
}

func TestUITestOnIssue(t *testing.T) {
	s, h, alex, ben, ai := uiTestTeam(t)
	ctx := context.Background()
	// Ben and Alex follow the issue: Ben is told about the result; Alex, who runs it, is not
	if err := s.store.Subscribe(ctx, 1, alex.user.ID, true); err != nil {
		t.Fatal(err)
	}
	ben.do("POST", "/api/v1/issues/WEB-1/comments", map[string]any{"body": "Seen it too."}, 201, nil)

	var info deployAnswer
	alex.do("GET", "/api/v1/issues/WEB-1/deploy", nil, 200, &info)
	if info.UITest != nil || len(info.UITests) != 0 {
		t.Fatalf("no tests yet: %+v", info)
	}

	alex.do("POST", "/api/v1/issues/WEB-1/deploy", map[string]any{"branch": "web-1-fix-login", "test": true}, 201, nil)
	text, _ := ai.started[0]["ref_text"].(string)
	if !strings.HasPrefix(text, "# WEB-1 Fix login\n") || !strings.Contains(text, "Login fails on Safari.") || strings.Contains(text, "a.png") {
		t.Fatalf("ref_text: %q", text)
	}
	if _, has := ai.started[0]["auto"]; has || ai.started[0]["test"] != true {
		t.Fatalf("started: %v", ai.started[0])
	}
	alex.do("GET", "/api/v1/issues/WEB-1/deploy", nil, 200, &info)
	if info.UITest == nil || info.UITest.Status != "running" || info.UITest.DeployID != 1 || info.UITest.Branch != "web-1-fix-login" ||
		info.UITest.StartedBy == nil || *info.UITest.StartedBy != alex.user.ID || info.UITest.ReportURL != "" || len(info.UITests) != 1 {
		t.Fatalf("running: %+v", info.UITest)
	}
	if got := uiTestComments(t, alex, "WEB-1"); len(got) != 0 {
		t.Fatalf("no comment while it runs: %v", got)
	}

	// it finishes with nobody looking: the server's watcher fills it in
	result := map[string]any{"v": 1, "outcome": "look", "label": "Needs a look", "reason": "1 of 2 checks could not be confirmed",
		"summary":  []string{"The login form posts again"},
		"criteria": []map[string]any{{"text": "Login works on Safari", "verdict": "met"}, {"text": "The error is shown", "verdict": "unchecked", "notes": "no way to make it fail"}},
		"screens":  []map[string]any{{"title": "Login", "verdict": "unsure", "notes": "button moved", "image": "visual/login.after.png"}}}
	ai.finish(1, "ok", map[string]any{"outcome": "look", "result": result, "url": "http://10.0.0.5:9000/run-1/"})
	waitFor(t, "the run to be filled in", func() bool {
		u, err := s.store.UITestOfDeploy(ctx, 1, 1)
		return err == nil && u.FinishedAt != nil && u.CommentID != nil
	})
	alex.do("GET", "/api/v1/issues/WEB-1/deploy", nil, 200, &info)
	u := info.UITest
	if u.Status != "ok" || u.Outcome != "look" || u.Verdict != "look" || u.Label != "Needs a look" || u.Reason != "1 of 2 checks could not be confirmed" ||
		u.SHA != "abc1234def5678" || u.URL != "http://10.0.0.5:9000/run-1/" || u.FinishedAt == nil || u.CommentID == nil || u.Auto ||
		u.ReportURL != "https://projects.example/api/v1/issues/WEB-1/deploy/1/report" {
		t.Fatalf("finished: %+v", u)
	}
	var kept struct {
		Criteria []struct{ Text, Verdict string }
	}
	if json.Unmarshal(u.Result, &kept) != nil || len(kept.Criteria) != 2 || kept.Criteria[1].Verdict != "unchecked" {
		t.Fatalf("result: %s", u.Result)
	}
	if len(info.UITests) != 1 || !noResult(info.UITests[0].Result) || info.UITests[0].Verdict != "look" {
		t.Fatalf("list: %+v", info.UITests)
	}
	hist := uiTestHistory(t, alex, "WEB-1")
	if len(hist) != 1 || hist[0].ToValue != "look" || hist[0].ToLabel != "UI test needs a look · web-1-fix-login" || hist[0].FromLabel != "web-1-fix-login" || hist[0].ActorApp != "ai" || hist[0].ActorID != nil {
		t.Fatalf("history: %+v", hist)
	}
	comments := uiTestComments(t, alex, "WEB-1")
	if len(comments) != 1 || comments[0].UserID != nil || comments[0].SourceApp != "ai" || comments[0].ID != *u.CommentID {
		t.Fatalf("comments: %+v", comments)
	}
	for _, want := range []string{"**UI test: Needs a look** · `web-1-fix-login` · abc1234", "1 of 2 checks could not be confirmed", "- The login form posts again",
		"- ✓ Login works on Safari", "- ? The error is shown — no way to make it fail", "- Login (not sure): button moved",
		"[Open the report](https://projects.example/api/v1/issues/WEB-1/deploy/1/report)"} {
		if !strings.Contains(comments[0].Body, want) {
			t.Errorf("comment lacks %q:\n%s", want, comments[0].Body)
		}
	}
	var inbox struct {
		Notifications []store.Notification `json:"notifications"`
	}
	ben.do("GET", "/api/v1/notifications", nil, 200, &inbox)
	told := 0
	for _, n := range inbox.Notifications {
		if n.Kind == "comment" && n.CommentID != nil && *n.CommentID == comments[0].ID {
			told++
		}
	}
	if told != 1 {
		t.Errorf("Ben follows the issue and should be told once, was told %d times: %+v", told, inbox)
	}
	inbox.Notifications = nil
	alex.do("GET", "/api/v1/notifications", nil, 200, &inbox)
	for _, n := range inbox.Notifications {
		if n.CommentID != nil && *n.CommentID == comments[0].ID {
			t.Errorf("Alex started the run and must not be told about it: %+v", n)
		}
	}

	// finishing happens once, whoever sees it again: the page's own poll, the issue's deploy answer, a second watcher
	row, _ := s.store.UITestOfDeploy(ctx, 1, 1)
	row.FinishedAt = nil
	if s.settleUITest(ctx, row, &aiDeploy{ID: 1, Status: "ok", Outcome: "passed"}) {
		t.Error("a finished run was filled in again")
	}
	alex.do("GET", "/api/v1/issues/WEB-1/deploy/1", nil, 200, nil)
	alex.do("GET", "/api/v1/issues/WEB-1/deploy", nil, 200, nil)
	s.watchUITest(row.ID)
	time.Sleep(60 * time.Millisecond)
	if n, m := len(uiTestComments(t, alex, "WEB-1")), len(uiTestHistory(t, alex, "WEB-1")); n != 1 || m != 1 {
		t.Fatalf("after seeing it again: %d comments, %d Activity entries", n, m)
	}
	if again, _ := s.store.UITestOfDeploy(ctx, 1, 1); again.Outcome != "look" {
		t.Fatalf("the result changed: %+v", again)
	}

	// ---- the report ----
	ai.files["1/"] = `<html><img src="visual/login.after.png"><script>alert(1)</script></html>`
	ai.files["1/visual/login.after.png"] = "PNG"
	get := func(c *apiClient, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		if c != nil {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	if w := get(nil, "/api/v1/issues/WEB-1/deploy/1/report"); w.Code != 401 {
		t.Fatalf("the issue's report link needs a session: %d", w.Code)
	}
	w := get(ben, "/api/v1/issues/WEB-1/deploy/1/report")
	loc := w.Header().Get("Location")
	if w.Code != 302 || !strings.HasPrefix(loc, "/uitest/") || !strings.HasSuffix(loc, "/") {
		t.Fatalf("report: %d %q", w.Code, loc)
	}
	// no session from here on: the pass is enough
	page := get(nil, loc)
	if page.Code != 200 || !strings.Contains(page.Body.String(), "login.after.png") || page.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("page: %d %q %q", page.Code, page.Header().Get("Content-Type"), page.Body.String())
	}
	for k, v := range map[string]string{"Content-Security-Policy": "sandbox", "X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer", "Cache-Control": "private, max-age=3600"} {
		if page.Header().Get(k) != v {
			t.Errorf("%s: %q, want %q", k, page.Header().Get(k), v)
		}
	}
	img := get(nil, loc+"visual/login.after.png")
	if img.Code != 200 || img.Body.String() != "PNG" || img.Header().Get("Content-Type") != "image/png" || img.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("picture: %d %q", img.Code, img.Header())
	}
	// a picture straight from the issue page
	w = get(alex, "/api/v1/issues/WEB-1/deploy/1/report?path=visual%2Flogin.after.png")
	if w.Code != 302 || !strings.HasSuffix(w.Header().Get("Location"), "/visual/login.after.png") {
		t.Fatalf("picture link: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := get(nil, strings.TrimSuffix(loc, "/")); w.Code != 302 || w.Header().Get("Location") != loc {
		t.Errorf("without the slash: %d %q", w.Code, w.Header().Get("Location"))
	}
	for _, bad := range []string{loc + "../1/", loc + "a/%2e%2e/%2e%2e/x", loc + "%2e%2e/secret"} {
		if w := get(nil, bad); w.Code != 400 || w.Header().Get("Content-Security-Policy") != "sandbox" {
			t.Errorf("%s: %d", bad, w.Code)
		}
	}
	if w := get(alex, "/api/v1/issues/WEB-1/deploy/1/report?path=..%2Fx"); w.Code != 400 {
		t.Errorf("path up: %d", w.Code)
	}
	pass := strings.Trim(strings.TrimPrefix(loc, "/uitest/"), "/")
	parts := strings.Split(pass, ".")
	for _, bad := range []string{strings.Join([]string{parts[0], "2", parts[2], parts[3]}, "."), pass[:len(pass)-2] + "xx", "1.1.1.x", "nonsense"} {
		if w := get(nil, "/uitest/"+bad+"/"); w.Code != 403 {
			t.Errorf("changed pass %q: %d", bad, w.Code)
		}
	}
	if w := get(nil, "/uitest/"); w.Code != 404 {
		t.Errorf("/uitest/ alone: %d", w.Code)
	}
	if w := get(nil, loc+"missing.png"); w.Code != 404 {
		t.Errorf("missing file: %d", w.Code)
	}
	// the run must be this issue's
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": 1, "title": "Other"}, 201, nil)
	if w := get(alex, "/api/v1/issues/WEB-2/deploy/1/report"); w.Code != 404 {
		t.Errorf("another issue's run: %d", w.Code)
	}
	if w := get(alex, "/api/v1/issues/WEB-1/deploy/99/report"); w.Code != 404 {
		t.Errorf("unknown run: %d", w.Code)
	}
	// someone outside the team gets nothing
	eve := person(t, s, h, "eve@example.com", "Eve", "member")
	if w := get(eve, "/api/v1/issues/WEB-1/deploy/1/report"); w.Code == 302 {
		t.Errorf("an outsider got a pass: %d", w.Code)
	}
	// no files over there (an older Pocket AI): the report on the test machine
	delete(ai.files, "1/")
	if w := get(nil, loc); w.Code != 302 || w.Header().Get("Location") != "http://10.0.0.5:9000/run-1/" {
		t.Errorf("no files: %d %q", w.Code, w.Header().Get("Location"))
	}

	// ---- a later run adds its own comment; an older Pocket AI says only ok / failed ----
	alex.do("POST", "/api/v1/issues/WEB-1/deploy", map[string]any{"branch": "web-1-fix-login", "test": true}, 201, nil)
	ai.finish(2, "failed", map[string]any{"error": "exit status 1"})
	waitFor(t, "the second run", func() bool {
		u, err := s.store.UITestOfDeploy(ctx, 1, 2)
		return err == nil && u.FinishedAt != nil && u.CommentID != nil
	})
	comments = uiTestComments(t, alex, "WEB-1")
	if len(comments) != 2 || !strings.HasPrefix(comments[1].Body, "**UI test: Failed** · `web-1-fix-login` · abc1234\n\nexit status 1") {
		t.Fatalf("second comment: %+v", comments)
	}
	alex.do("GET", "/api/v1/issues/WEB-1/deploy", nil, 200, &info)
	if info.UITest.DeployID != 2 || info.UITest.Outcome != "" || info.UITest.Verdict != "failed" || info.UITest.Reason != "exit status 1" || len(info.UITests) != 2 || info.UITests[1].DeployID != 1 {
		t.Fatalf("after the second: %+v / %+v", info.UITest, info.UITests)
	}
	if hist := uiTestHistory(t, alex, "WEB-1"); len(hist) != 2 || hist[1].ToLabel != "UI test failed · web-1-fix-login" {
		t.Fatalf("history: %+v", hist)
	}

	// ---- the team switches the comment off ----
	var st store.TeamUITests
	alex.do("GET", "/api/v1/teams/WEB/ui-test", nil, 200, &st)
	if !st.Comment || st.Auto || st.AutoBy != nil {
		t.Fatalf("defaults: %+v", st)
	}
	if code := ben.status("PUT", "/api/v1/teams/WEB/ui-test", map[string]any{"comment": false}); code != 403 {
		t.Fatalf("a member changed the team's choice: %d", code)
	}
	alex.do("PUT", "/api/v1/teams/WEB/ui-test", map[string]any{"comment": false}, 200, &st)
	if st.Comment || st.Auto {
		t.Fatalf("saved: %+v", st)
	}
	alex.do("POST", "/api/v1/issues/WEB-1/deploy", map[string]any{"branch": "web-1-fix-login", "test": true}, 201, nil)
	ai.finish(3, "ok", map[string]any{"outcome": "passed"})
	waitFor(t, "the third run", func() bool {
		u, err := s.store.UITestOfDeploy(ctx, 1, 3)
		return err == nil && u.FinishedAt != nil
	})
	if n, m := len(uiTestComments(t, alex, "WEB-1")), len(uiTestHistory(t, alex, "WEB-1")); n != 2 || m != 3 {
		t.Fatalf("comment off: %d comments, %d Activity entries", n, m)
	}

	// a plain deploy is no UI test
	alex.do("POST", "/api/v1/issues/WEB-1/deploy", map[string]any{"branch": "web-1-fix-login"}, 201, nil)
	if _, has := ai.started[3]["ref_text"]; has {
		t.Error("a plain deploy needs no issue text")
	}
	if _, err := s.store.UITestOfDeploy(ctx, 1, 4); err == nil {
		t.Error("a plain deploy was remembered as a UI test")
	}
}

// A run that finished while the server was down is settled when it starts
// again, and one whose page poll sees it first is settled by that.
func TestUITestResumedAndSeen(t *testing.T) {
	s, _, alex, _, ai := uiTestTeam(t)
	ctx := context.Background()
	s.uiPoll = time.Hour // the watcher asks once and then sleeps: what settles here is the page's poll
	alex.do("POST", "/api/v1/issues/WEB-1/deploy", map[string]any{"branch": "b", "test": true}, 201, nil)
	time.Sleep(30 * time.Millisecond)
	ai.finish(1, "ok", map[string]any{"outcome": "passed"})
	var run map[string]any
	alex.do("GET", "/api/v1/issues/WEB-1/deploy/1", nil, 200, &run)
	u, err := s.store.UITestOfDeploy(ctx, 1, 1)
	if err != nil || u.FinishedAt == nil || u.Outcome != "passed" || u.CommentID == nil {
		t.Fatalf("the page's poll did not settle it: %+v %v", u, err)
	}

	// a row left open by a stop: resumed
	if _, err := s.store.AddUITest(ctx, &store.UITest{IssueID: 1, DeployID: 2, Branch: "b", StartedBy: &alex.user.ID}); err != nil {
		t.Fatal(err)
	}
	ai.mu.Lock()
	ai.deploys[2] = map[string]any{"id": 2, "branch": "b", "status": "ok", "outcome": "skipped", "test": true, "result": map[string]any{"reason": "needs a deploy first"}}
	ai.mu.Unlock()
	s.resumeUITests(ctx)
	waitFor(t, "the resumed run", func() bool {
		u, err := s.store.UITestOfDeploy(ctx, 1, 2)
		return err == nil && u.FinishedAt != nil && u.CommentID != nil
	})
	u, _ = s.store.UITestOfDeploy(ctx, 1, 2)
	if u.Outcome != "skipped" || u.Reason != "needs a deploy first" {
		t.Fatalf("resumed: %+v", u)
	}
	comments := uiTestComments(t, alex, "WEB-1")
	if len(comments) != 2 || comments[1].Body != "**UI test: Not run** · `b`\n\nneeds a deploy first" {
		t.Fatalf("comments: %+v", comments)
	}

	// a test of this issue started somewhere else shows up in the issue's deploy answer: adopted and settled
	ai.mu.Lock()
	ai.started = append(ai.started, map[string]any{}, map[string]any{}) // the slot's newest run is the third
	ai.deploys[3] = map[string]any{"id": 3, "branch": "b", "ref": "WEB-1", "status": "failed", "outcome": "failed", "test": true, "error": "2 checks failed",
		"started_at": time.Now().UTC().Format(time.RFC3339), "finished_at": time.Now().UTC().Format(time.RFC3339)}
	ai.mu.Unlock()
	var info deployAnswer
	alex.do("GET", "/api/v1/issues/WEB-1/deploy", nil, 200, &info)
	if info.UITest == nil || info.UITest.DeployID != 3 || info.UITest.Verdict != "failed" || info.UITest.Reason != "2 checks failed" || len(info.UITests) != 3 {
		t.Fatalf("adopted: %+v", info.UITest)
	}
}

func TestQueueUITestRules(t *testing.T) {
	s, _, alex, _, _ := uiTestTeam(t)
	ctx := context.Background()
	t0 := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	queue := func(branch, sha string, at time.Time) bool {
		t.Helper()
		ok, err := s.store.QueueUITest(ctx, 1, branch, sha, alex.user.ID, at)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	waiting := func() []store.QueuedUITest {
		t.Helper()
		list, err := s.store.WaitingUITests(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	if !queue("b", "aaaaaaa1111", t0) {
		t.Fatal("first push not queued")
	}
	if queue("b", "aaaaaaa1111", t0.Add(time.Minute)) || queue("b", "aaaaaaa", t0.Add(time.Minute)) {
		t.Fatal("the same commit was queued twice")
	}
	if w := waiting(); len(w) != 1 || !w[0].PushedAt.Equal(t0) {
		t.Fatalf("a repeated commit must not restart the wait: %+v", w)
	}
	// a newer push replaces the waiting one and the quiet time starts again
	if !queue("b", "bbbbbbb2222", t0.Add(4*time.Minute)) {
		t.Fatal("newer push not queued")
	}
	w := waiting()
	if len(w) != 1 || w[0].SHA != "bbbbbbb2222" || !w[0].PushedAt.Equal(t0.Add(4*time.Minute)) || w[0].UserID != alex.user.ID {
		t.Fatalf("replaced: %+v", w)
	}
	// another branch of the issue waits on its own
	if !queue("other", "ccccccc3333", t0.Add(5*time.Minute)) || len(waiting()) != 2 {
		t.Fatal("another branch")
	}
	// started or dropped: that commit never comes back, a new one does
	if err := s.store.CloseQueuedUITest(ctx, w[0].ID, "started", "", 9); err != nil {
		t.Fatal(err)
	}
	if queue("b", "bbbbbbb2222", t0.Add(time.Hour)) {
		t.Fatal("a commit that already ran was queued again")
	}
	if !queue("b", "ddddddd4444", t0.Add(time.Hour)) {
		t.Fatal("a new commit after a run")
	}
	// a commit someone tested by hand is not run again by itself
	if _, err := s.store.AddUITest(ctx, &store.UITest{IssueID: 1, DeployID: 50, Branch: "b", SHA: "eeeeeee5555666"}); err != nil {
		t.Fatal(err)
	}
	if queue("b", "eeeeeee5555", t0.Add(2*time.Hour)) {
		t.Fatal("a commit tested by hand was queued")
	}
	// nothing to queue without a branch or a person
	if ok, _ := s.store.QueueUITest(ctx, 1, "", "fffffff", alex.user.ID, t0); ok {
		t.Fatal("no branch")
	}
	if ok, _ := s.store.QueueUITest(ctx, 1, "b", "fffffff", 0, t0); ok {
		t.Fatal("no person")
	}

	// when to try
	q := store.QueuedUITest{PushedAt: t0}
	for at, want := range map[time.Duration]string{0: "wait", 9*time.Minute + 59*time.Second: "wait", 10 * time.Minute: "try", 3 * time.Hour: "try",
		6*time.Hour + 10*time.Minute: "try", 6*time.Hour + 11*time.Minute: "give_up"} {
		if got := queueStep(q, t0.Add(at)); got != want {
			t.Errorf("after %v: %s, want %s", at, got, want)
		}
	}
	for msg, want := range map[string]string{
		"/api/v1/link/deploys answered 409 WEB-9 is being deployed right now": "busy",
		"/api/v1/link/deploys answered 400 this project has no UI test":       "drop",
		"/api/v1/link/deploys answered 403 not yours":                         "drop",
		"/api/v1/link/deploys answered 502 ":                                  "later",
		"dial tcp 127.0.0.1:1: connect: connection refused":                   "later",
	} {
		if got := startFailure(fmt.Errorf("%s", msg)); got != want {
			t.Errorf("%q: %s, want %s", msg, got, want)
		}
	}
}

func TestUITestByItself(t *testing.T) {
	s, h, alex, ben, ai := uiTestTeam(t)
	ctx := context.Background()
	team, _ := s.store.GetTeam(ctx, 1)
	hook := func(action, sha string) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"action": action, "number": 12, "repository": map[string]any{"full_name": "acme/web"},
			"pull_request": map[string]any{"title": "WEB-1 Fix login", "html_url": "https://github.com/acme/web/pull/12", "state": "open",
				"head": map[string]any{"ref": "web-1-fix-login", "sha": sha}}})
		req := httptest.NewRequest("POST", "/hooks/git/"+team.GitSecret, bytes.NewReader(body))
		req.Header.Set("X-GitHub-Event", "pull_request")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("hook: %d %s", w.Code, w.Body.String())
		}
	}
	waiting := func() []store.QueuedUITest {
		list, _ := s.store.WaitingUITests(ctx)
		return list
	}
	state := func(id int64) (st, note string) {
		_ = s.store.DB.QueryRow(`SELECT state, note FROM ui_test_queue WHERE id = ?`, id).Scan(&st, &note)
		return
	}

	// off by default: a pull request queues nothing
	hook("opened", "1111111aaaa")
	if len(waiting()) != 0 {
		t.Fatal("queued although the team never switched it on")
	}
	var st store.TeamUITests
	alex.do("PUT", "/api/v1/teams/WEB/ui-test", map[string]any{"auto": true}, 200, &st)
	if !st.Auto || st.AutoBy == nil || *st.AutoBy != alex.user.ID || !st.Comment {
		t.Fatalf("switched on: %+v", st)
	}

	// new commits: queued, then replaced by the next push
	hook("synchronize", "2222222bbbb")
	hook("synchronize", "2222222bbbb")
	hook("synchronized", "3333333cccc") // Forgejo's word
	w := waiting()
	if len(w) != 1 || w[0].SHA != "3333333cccc" || w[0].Branch != "web-1-fix-login" || w[0].UserID != alex.user.ID {
		t.Fatalf("waiting: %+v", w)
	}
	hook("edited", "4444444dddd") // not new commits
	if w := waiting(); len(w) != 1 || w[0].SHA != "3333333cccc" {
		t.Fatalf("an edit queued a run: %+v", w)
	}

	// the branch is not quiet yet
	s.uiTestQueueJob(ctx, time.Now().Add(9*time.Minute))
	if ai.count() != 0 {
		t.Fatal("started before the branch was quiet")
	}
	// the test machine is busy: it stays queued
	ai.mu.Lock()
	ai.busy = true
	ai.mu.Unlock()
	s.uiTestQueueJob(ctx, time.Now().Add(11*time.Minute))
	if w := waiting(); len(w) != 1 || w[0].Tries != 1 || ai.count() != 0 {
		t.Fatalf("busy: %+v", w)
	}
	ai.mu.Lock()
	ai.busy = false
	ai.mu.Unlock()
	s.uiTestQueueJob(ctx, time.Now().Add(12*time.Minute))
	if ai.count() != 1 || len(waiting()) != 0 {
		t.Fatalf("not started: %d runs, %+v", ai.count(), waiting())
	}
	got := ai.started[0]
	if got["auto"] != true || got["test"] != true || got["branch"] != "web-1-fix-login" || got["ref"] != "WEB-1" || !strings.HasPrefix(got["ref_text"].(string), "# WEB-1 Fix login") {
		t.Fatalf("started: %v", got)
	}
	if st, _ := state(w[0].ID); st != "started" {
		t.Fatalf("queue row: %s", st)
	}
	run, err := s.store.UITestOfDeploy(ctx, 1, 1)
	if err != nil || !run.Auto || run.StartedBy == nil || *run.StartedBy != alex.user.ID {
		t.Fatalf("run: %+v %v", run, err)
	}
	// the same commit again: never
	hook("synchronize", "3333333cccc")
	if len(waiting()) != 0 {
		t.Fatal("the commit that just ran was queued again")
	}

	// it ran nothing (it needed a deploy): the Activity says so, no comment
	ai.finish(1, "ok", map[string]any{"outcome": "skipped", "result": map[string]any{"reason": "needs a deploy"}})
	waitFor(t, "the run by itself", func() bool {
		u, err := s.store.UITestOfDeploy(ctx, 1, 1)
		return err == nil && u.FinishedAt != nil
	})
	time.Sleep(30 * time.Millisecond)
	if c := uiTestComments(t, alex, "WEB-1"); len(c) != 0 {
		t.Fatalf("a skipped run by itself must not comment: %+v", c)
	}
	hist := uiTestHistory(t, alex, "WEB-1")
	if len(hist) != 1 || hist[0].ToLabel != "UI test not run by itself: needs a deploy — start it from the issue" || hist[0].ToValue != "skipped" || hist[0].FromValue != "auto" {
		t.Fatalf("history: %+v", hist)
	}

	// a run by itself that found something comments like any other, and tells its person too
	hook("synchronize", "5555555eeee")
	s.uiTestQueueJob(ctx, time.Now().Add(11*time.Minute))
	if ai.count() != 2 {
		t.Fatalf("second run not started: %d", ai.count())
	}
	ai.finish(2, "failed", map[string]any{"outcome": "failed", "result": map[string]any{"reason": "The login page is blank"}})
	waitFor(t, "the second run by itself", func() bool {
		u, err := s.store.UITestOfDeploy(ctx, 1, 2)
		return err == nil && u.CommentID != nil
	})
	c := uiTestComments(t, alex, "WEB-1")
	if len(c) != 1 || !strings.Contains(c[0].Body, "The login page is blank") {
		t.Fatalf("comment: %+v", c)
	}

	// given up after six hours of a busy machine
	hook("synchronize", "6666666ffff")
	ai.mu.Lock()
	ai.busy = true
	ai.mu.Unlock()
	w = waiting()
	s.uiTestQueueJob(ctx, time.Now().Add(6*time.Hour+5*time.Minute))
	if len(waiting()) != 1 {
		t.Fatal("dropped too early")
	}
	s.uiTestQueueJob(ctx, time.Now().Add(6*time.Hour+11*time.Minute))
	if st, note := state(w[0].ID); st != "dropped" || !strings.Contains(note, "gave up") || len(waiting()) != 0 {
		t.Fatalf("give up: %s %q", st, note)
	}
	ai.mu.Lock()
	ai.busy = false
	ai.mu.Unlock()

	// no UI test set up for the project: dropped quietly
	hook("synchronize", "7777777aaaa")
	ai.mu.Lock()
	ai.noTest = true
	ai.mu.Unlock()
	w = waiting()
	s.uiTestQueueJob(ctx, time.Now().Add(11*time.Minute))
	if st, note := state(w[0].ID); st != "dropped" || !strings.Contains(note, "no UI test") || ai.count() != 2 {
		t.Fatalf("no test set up: %s %q", st, note)
	}
	ai.mu.Lock()
	ai.noTest = false
	ai.mu.Unlock()

	// the person it runs as may no longer deploy there: dropped quietly
	alex.do("PUT", "/api/v1/teams/WEB/ui-test", map[string]any{"auto": false}, 200, nil)
	alex.do("PATCH", fmt.Sprintf("/api/v1/teams/WEB/members/%d", ben.user.ID), map[string]any{"role": "admin"}, 200, nil)
	ben.do("PUT", "/api/v1/teams/WEB/ui-test", map[string]any{"auto": true}, 200, &st)
	if st.AutoBy == nil || *st.AutoBy != ben.user.ID {
		t.Fatalf("it runs as whoever switched it on: %+v", st)
	}
	hook("synchronize", "8888888bbbb")
	w = waiting()
	if len(w) != 1 || w[0].UserID != ben.user.ID {
		t.Fatalf("queued as: %+v", w)
	}
	alex.do("PATCH", fmt.Sprintf("/api/v1/teams/WEB/members/%d", ben.user.ID), map[string]any{"role": "guest"}, 200, nil)
	s.uiTestQueueJob(ctx, time.Now().Add(11*time.Minute))
	if st, note := state(w[0].ID); st != "dropped" || !strings.Contains(note, "may not deploy") || ai.count() != 2 {
		t.Fatalf("may not: %s %q", st, note)
	}
}

// GitHub cannot reach a private Pocket Projects with webhooks: new commits
// are noticed by the status check that runs every few minutes.
func TestUITestQueuedByPRCheck(t *testing.T) {
	var mu sync.Mutex
	prs := map[string]string{}
	set := func(n int, state, sha string, draft bool) {
		mu.Lock()
		defer mu.Unlock()
		prs[fmt.Sprintf("/repos/acme/web/pulls/%d", n)] = fmt.Sprintf(`{"title":"PR %d","state":%q,"merged":false,"draft":%v,"head":{"ref":"branch-%d","sha":%q}}`, n, state, draft, n, sha)
	}
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		body, ok := prs[r.URL.Path]
		if !ok {
			w.WriteHeader(404)
			return
		}
		w.Write([]byte(body))
	}))
	defer gh.Close()
	old := githubAPI
	githubAPI = gh.URL
	defer func() { githubAPI = old }()

	s, _, alex, _, _ := uiTestTeam(t)
	ctx := context.Background()
	waiting := func() map[string]string { // branch → commit
		out := map[string]string{}
		list, _ := s.store.WaitingUITests(ctx)
		for _, q := range list {
			out[q.Branch] = q.SHA
		}
		return out
	}
	// a pull request that was there before: attached days ago, its commit not known yet
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": 1, "title": "Old one"}, 201, nil)
	alex.do("POST", "/api/v1/issues/WEB-2/pull-requests", map[string]any{"url": "https://github.com/acme/web/pull/2", "branch": "branch-2"}, 201, nil)
	if _, err := s.store.DB.Exec(`UPDATE attachments SET created_at = '2026-12-01T10:00:00.000Z' WHERE url LIKE '%/pull/2'`); err != nil {
		t.Fatal(err)
	}
	set(2, "open", "2222222aaaa", false)
	alex.do("PUT", "/api/v1/teams/WEB/git-token", map[string]any{"github_token": "ghp_secret1234"}, 200, nil)
	alex.do("PUT", "/api/v1/teams/WEB/ui-test", map[string]any{"auto": true}, 200, nil)
	s.checkPRs(ctx, 0, 0)
	if w := waiting(); len(w) != 0 {
		t.Fatalf("an old pull request seen for the first time must not start a run: %v", w)
	}
	// a pull request attached now counts as opened
	set(1, "open", "1111111aaaa", false)
	alex.do("POST", "/api/v1/issues/WEB-1/pull-requests", map[string]any{"url": "https://github.com/acme/web/pull/1"}, 201, nil)
	if w := waiting(); len(w) != 1 || w["branch-1"] != "1111111aaaa" {
		t.Fatalf("opened: %v", w)
	}
	s.checkPRs(ctx, 0, 0)
	if w := waiting(); len(w) != 1 {
		t.Fatalf("nothing new, yet: %v", w)
	}
	// new commits on both
	set(1, "open", "1111111bbbb", false)
	set(2, "open", "2222222bbbb", false)
	s.checkPRs(ctx, 0, 0)
	if w := waiting(); len(w) != 2 || w["branch-1"] != "1111111bbbb" || w["branch-2"] != "2222222bbbb" {
		t.Fatalf("new commits: %v", w)
	}
	// a draft waits until it is ready for review
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": 1, "title": "Draft"}, 201, nil)
	set(3, "open", "3333333aaaa", true)
	alex.do("POST", "/api/v1/issues/WEB-3/pull-requests", map[string]any{"url": "https://github.com/acme/web/pull/3"}, 201, nil)
	set(3, "open", "3333333bbbb", true)
	s.checkPRs(ctx, 0, 0)
	if w := waiting(); len(w) != 2 {
		t.Fatalf("a draft was queued: %v", w)
	}
	set(3, "open", "3333333bbbb", false)
	s.checkPRs(ctx, 0, 0)
	if w := waiting(); len(w) != 3 || w["branch-3"] != "3333333bbbb" {
		t.Fatalf("ready for review: %v", w)
	}
	// the commit survives a refresh of the attachment by another source
	att, _ := s.store.FindAttachment(ctx, 1, "git", "https://github.com/acme/web/pull/1")
	alex.do("POST", "/api/v1/issues/WEB-1/pull-requests", map[string]any{"url": "https://github.com/acme/web/pull/1", "branch": "branch-1"}, 201, nil)
	again, _ := s.store.FindAttachment(ctx, 1, "git", "https://github.com/acme/web/pull/1")
	if !strings.Contains(string(att.Meta), "1111111bbbb") || !strings.Contains(string(again.Meta), "1111111bbbb") {
		t.Fatalf("head commit lost: %s → %s", att.Meta, again.Meta)
	}
}
