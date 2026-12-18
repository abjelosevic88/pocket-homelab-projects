package server

import (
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

func TestStepsFromAnswer(t *testing.T) {
	full := "I read the pull request.\n\n## How to test WEB-7\n\n**What changed:** Declined questions are hidden.\n\n**Steps**\n1. Open Questions → the list shows.\n2. Decline one → it is gone.\n"
	got, ok := stepsFromAnswer(full)
	if !ok || !strings.HasPrefix(got, "**What changed:** Declined questions are hidden.") || !strings.HasSuffix(got, "2. Decline one → it is gone.") {
		t.Fatalf("full: %v %q", ok, got)
	}
	// two headings (a draft, then the real one): the last counts
	if got, ok := stepsFromAnswer("## How to test WEB-7\n1. old\n\nBetter:\n\n### How to test WEB-7 (final)\n\n**Steps**\n1. new → works"); !ok || got != "**Steps**\n1. new → works" {
		t.Errorf("last heading: %v %q", ok, got)
	}
	// no heading, but steps: taken as they are
	if got, ok := stepsFromAnswer("**Steps**\n1. Open the page → it loads"); !ok || got != "**Steps**\n1. Open the page → it loads" {
		t.Errorf("no heading: %v %q", ok, got)
	}
	// nothing to check by hand is an answer too
	if _, ok := stepsFromAnswer("## How to test WEB-9\n\n**What changed:** A nightly clean-up.\n\n**Can't be checked by hand**\n- It runs at night; the engineer checked the logs."); !ok {
		t.Error("nothing by hand: not taken")
	}
	for name, bad := range map[string]string{
		"empty":         "",
		"a question":    "Which environment should I look at?",
		"heading alone": "## How to test WEB-7\n",
		"refusal":       "## How to test WEB-7\n\nI could not read the repository.",
	} {
		if got, ok := stepsFromAnswer(bad); ok {
			t.Errorf("%s: taken as steps: %q", name, got)
		}
	}
	long, ok := stepsFromAnswer("## How to test WEB-7\n\n**Steps**\n1. " + strings.Repeat("žš ", 20000))
	if !ok || len(long) > testStepsMax || strings.ContainsRune(long, '\uFFFD') {
		t.Errorf("long: %v %d", ok, len(long))
	}
}

func TestStepsVerdict(t *testing.T) {
	steps := "## How to test WEB-1\n\n**Steps**\n1. Sign in → the dashboard opens"
	for _, c := range []struct {
		name    string
		a       stepsAnswer
		age     time.Duration
		verdict string
	}{
		{"running", stepsAnswer{Status: "running", Answer: "Reading…"}, time.Minute, ""},
		{"done", stepsAnswer{Status: "idle", Answer: steps}, 5 * time.Minute, "done"},
		{"just started", stepsAnswer{Status: "idle"}, 10 * time.Second, ""},
		{"said nothing", stepsAnswer{Status: "idle"}, 5 * time.Minute, "failed"},
		{"no steps", stepsAnswer{Status: "idle", Answer: "Which page do you mean?"}, 5 * time.Minute, "failed"},
		{"error", stepsAnswer{Status: "error"}, time.Minute, "failed"},
		{"waiting", stepsAnswer{Status: "waiting"}, 10 * time.Minute, ""},
		{"waited too long", stepsAnswer{Status: "waiting"}, time.Hour, "failed"},
		{"too long", stepsAnswer{Status: "running"}, time.Hour, "failed"},
	} {
		if v, _, why := stepsVerdict(c.a, c.age); v != c.verdict || (v == "failed") != (why != "") {
			t.Errorf("%s: %q (%q), want %q", c.name, v, why, c.verdict)
		}
	}
}

// stepsAI is a made-up Pocket AI that writes test steps in the background.
type stepsAI struct {
	mu      sync.Mutex
	drafts  []map[string]any       // what was asked for, in order
	answers map[string]stepsAnswer // draft id → what GET …/answer says
	deleted []string
	refuse  int // POST answers this status (0 = takes it)
	srv     *httptest.Server
}

func newStepsAI(t *testing.T) *stepsAI {
	f := &stepsAI{answers: map[string]stepsAnswer{}}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		switch {
		case r.Method == "POST" && p == "/api/v1/link/drafts":
			if f.refuse != 0 {
				w.WriteHeader(f.refuse)
				w.Write([]byte(`{"error":"an admin has not allowed you to run agents on this server"}`))
				return
			}
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			f.drafts = append(f.drafts, body)
			id := fmt.Sprintf("d%d", len(f.drafts))
			f.answers[id] = stepsAnswer{Status: "running"}
			w.WriteHeader(201)
			json.NewEncoder(w).Encode(map[string]any{"id": id, "url": "/t/" + id, "thread_id": "t" + id, "status": "running", "files": []any{}})
		case r.Method == "GET" && strings.HasPrefix(p, "/api/v1/link/drafts/") && strings.HasSuffix(p, "/answer"):
			a, ok := f.answers[strings.TrimSuffix(strings.TrimPrefix(p, "/api/v1/link/drafts/"), "/answer")]
			if !ok {
				w.WriteHeader(404)
				w.Write([]byte(`{"error":"not found"}`))
				return
			}
			json.NewEncoder(w).Encode(a)
		case r.Method == "GET" && p == "/api/v1/link/agent-options":
			w.Write([]byte(`{"default_provider":"claude","providers":[{"id":"claude","available":true,"readonly_mode":"plan","default_mode":"default",
				"modes":[{"id":"default"},{"id":"acceptEdits"},{"id":"plan"},{"id":"auto"},{"id":"bypassPermissions"}]}]}`))
		case r.Method == "DELETE" && strings.HasPrefix(p, "/api/v1/link/threads/"):
			f.deleted = append(f.deleted, strings.TrimPrefix(p, "/api/v1/link/threads/"))
			w.WriteHeader(204)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *stepsAI) say(id string, a stepsAnswer) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers[id] = a
}

func (f *stepsAI) asked() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.drafts...)
}

func (f *stepsAI) gone() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.deleted...)
}

type stepsOut struct {
	TestSteps *store.TestSteps `json:"test_steps"`
}

func TestUnattendedMode(t *testing.T) {
	var o agentOptions
	if err := json.Unmarshal([]byte(`{"default_provider":"claude","providers":[
		{"id":"claude","default_mode":"default","modes":[{"id":"default"},{"id":"plan"},{"id":"auto"},{"id":"bypassPermissions"}]},
		{"id":"codex","default_mode":"on-request","modes":[{"id":"read-only"},{"id":"on-request"},{"id":"full-access"}]}]}`), &o); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ provider, mode, want string }{
		{"", "", "auto"}, {"claude", "default", "auto"}, {"claude", "plan", "auto"}, {"claude", "acceptEdits", "auto"},
		{"claude", "auto", "auto"}, {"claude", "bypassPermissions", "bypassPermissions"},
		{"codex", "on-request", "on-request"}, {"codex", "full-access", "full-access"}, {"other", "x", "x"},
	} {
		if got := o.unattendedMode(c.provider, c.mode); got != c.want {
			t.Errorf("unattendedMode(%q, %q) = %q, want %q", c.provider, c.mode, got, c.want)
		}
	}
}

func TestTestSteps(t *testing.T) {
	s, h := apiServer(t)
	s.stepsPoll = 15 * time.Millisecond
	alex := person(t, s, h, "alex@example.com", "Alex", "admin")
	marie := person(t, s, h, "marie@example.com", "Marie", "member")
	guest := person(t, s, h, "gil@example.com", "Gil", "member")
	var team store.Team
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Web", "key": "WEB", "preset": "software"}, 201, &team)
	alex.do("POST", "/api/v1/teams/WEB/members", map[string]any{"user_id": marie.user.ID, "role": "member"}, 200, nil)
	alex.do("POST", "/api/v1/teams/WEB/members", map[string]any{"user_id": guest.user.ID, "role": "guest"}, 200, nil)
	alex.do("PUT", "/api/v1/teams/WEB/releases/settings", map[string]any{"enabled": true, "repo": "acme/app", "testers": []int64{marie.user.ID}}, 200, nil)
	if _, err := s.store.DB.Exec(`UPDATE team_releases SET since = '2000-01-01'`); err != nil {
		t.Fatal(err)
	}
	var is store.Issue
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": team.ID, "title": "Hide declined questions", "description": "Declined questions should disappear from the list."}, 201, &is)
	alex.do("POST", "/api/v1/issues/WEB-1/comments", map[string]any{"body": "Only on the Questions page."}, 201, nil)
	alex.do("POST", "/api/v1/issues/WEB-1/attachments", map[string]any{"kind": "pull_request", "url": "https://github.com/acme/app/pull/12", "title": "Hide declined questions"}, 201, nil)
	if _, err := s.store.DB.Exec(`UPDATE attachments SET kind = 'pull_request', state = 'merged' WHERE issue_id = ?`, is.ID); err != nil {
		t.Fatal(err)
	}

	// nothing yet: the issue says so
	var d struct {
		TestSteps *store.TestSteps `json:"test_steps"`
		History   []store.History  `json:"history"`
	}
	alex.do("GET", "/api/v1/issues/WEB-1", nil, 200, &d)
	if d.TestSteps != nil {
		t.Fatalf("steps before any were written: %+v", d.TestSteps)
	}

	// nobody's Pocket AI is set up: a clear refusal, nothing kept
	var e struct{ Error string }
	marie.do("POST", "/api/v1/issues/WEB-1/test-steps/write", map[string]any{}, 400, &e)
	if !strings.Contains(e.Error, "Write them by hand") {
		t.Errorf("refusal: %q", e.Error)
	}
	var out stepsOut
	marie.do("GET", "/api/v1/issues/WEB-1/test-steps", nil, 200, &out)
	if out.TestSteps != nil {
		t.Fatalf("a refusal left a row: %+v", out.TestSteps)
	}

	ai := newStepsAI(t)
	connectAI(t, s, alex.user.ID, ai.srv.URL)
	alex.do("PUT", "/api/v1/teams/WEB/ai", map[string]any{"cwd": "/work/web", "host_id": 3}, 200, nil)
	alex.do("PUT", "/api/v1/teams/WEB/test-steps", map[string]any{"guide": "Test on https://dev.example with your own account."}, 200, nil)

	// Alex asks: it runs with his Pocket AI, in the background
	alex.do("POST", "/api/v1/issues/WEB-1/test-steps/write", map[string]any{"note": "Mind the empty list."}, 202, &out)
	if out.TestSteps == nil || out.TestSteps.State != "writing" || out.TestSteps.Body != "" {
		t.Fatalf("after asking: %+v", out.TestSteps)
	}
	asked := ai.asked()
	if len(asked) != 1 {
		t.Fatalf("drafts: %d", len(asked))
	}
	text, _ := asked[0]["text"].(string)
	for _, want := range []string{"Write the test steps for WEB-1", "Marie will follow them", "## How to test WEB-1", "Mind the empty list.",
		"Test on https://dev.example with your own account.", "Declined questions should disappear from the list.", "## Pull requests", "https://github.com/acme/app/pull/12", "(merged)",
		"Only on the Questions page.", "State: "} {
		if !strings.Contains(text, want) {
			t.Errorf("the prompt misses %q:\n%s", want, text)
		}
	}
	// nobody watches that conversation: not in a mode that asks before every command
	if asked[0]["mode"] != "auto" {
		t.Errorf("mode: %v", asked[0]["mode"])
	}
	if asked[0]["start"] != true || asked[0]["cwd"] != "/work/web" || asked[0]["host_id"] != float64(3) || asked[0]["ref"] != "WEB-1" || asked[0]["title"] != "WEB-1 · Test steps" {
		t.Errorf("draft: %+v", asked[0])
	}
	// a second ask while it writes is refused
	alex.do("POST", "/api/v1/issues/WEB-1/test-steps/write", map[string]any{}, 409, nil)
	// a guest may read, not ask or write
	guest.do("GET", "/api/v1/issues/WEB-1/test-steps", nil, 200, &out)
	guest.do("POST", "/api/v1/issues/WEB-1/test-steps/write", map[string]any{}, 403, nil)
	guest.do("PUT", "/api/v1/issues/WEB-1/test-steps", map[string]any{"body": "1. x"}, 403, nil)

	// it asks for an OK and stands still: the issue says so; the way to the
	// conversation is for the person whose Pocket AI it is
	ai.say("d1", stepsAnswer{Status: "waiting"})
	waitFor(t, "the waiting", func() bool {
		alex.do("GET", "/api/v1/issues/WEB-1/test-steps", nil, 200, &out)
		return out.TestSteps != nil && out.TestSteps.WaitingSince != nil
	})
	if out.TestSteps.State != "writing" || !strings.HasSuffix(out.TestSteps.URL, "/t/d1") {
		t.Errorf("waiting, for the one it runs as: %+v", out.TestSteps)
	}
	out = stepsOut{} // a field left out of the answer must not stay from the one before
	marie.do("GET", "/api/v1/issues/WEB-1/test-steps", nil, 200, &out)
	if out.TestSteps.WaitingSince == nil || out.TestSteps.URL != "" {
		t.Errorf("waiting, for a teammate: %+v", out.TestSteps)
	}
	ai.say("d1", stepsAnswer{Status: "running"})
	waitFor(t, "going on", func() bool {
		alex.do("GET", "/api/v1/issues/WEB-1/test-steps", nil, 200, &out)
		return out.TestSteps != nil && out.TestSteps.WaitingSince == nil
	})

	ai.say("d1", stepsAnswer{Status: "idle", Answer: "Done.\n\n## How to test WEB-1\n\n**What changed:** Declined questions are hidden.\n\n**Steps**\n1. Open Questions → the list shows.\n2. Decline one → it is gone."})
	waitFor(t, "the steps", func() bool {
		marie.do("GET", "/api/v1/issues/WEB-1/test-steps", nil, 200, &out)
		return out.TestSteps != nil && out.TestSteps.State == "" && out.TestSteps.Body != ""
	})
	ts := out.TestSteps
	if ts.Source != "ai" || ts.WrittenBy == nil || *ts.WrittenBy != alex.user.ID || !strings.HasPrefix(ts.Body, "**What changed:**") || strings.Contains(ts.Body, "How to test") {
		t.Errorf("written: %+v", ts)
	}
	if len(ai.gone()) != 0 {
		t.Errorf("a conversation someone asked for was deleted: %v", ai.gone())
	}
	alex.do("GET", "/api/v1/issues/WEB-1", nil, 200, &d)
	if d.TestSteps == nil || d.TestSteps.Body != ts.Body {
		t.Errorf("the issue does not carry its steps: %+v", d.TestSteps)
	}
	found := false
	for _, x := range d.History {
		if x.Field == "test_steps" && x.ToValue == "written" && x.ActorApp == "ai" {
			found = true
		}
	}
	if !found {
		t.Errorf("no Activity entry: %+v", d.History)
	}

	// Marie has no Pocket AI: without the team's switch she can't ask…
	marie.do("POST", "/api/v1/issues/WEB-1/test-steps/write", map[string]any{}, 400, nil)
	// …a member can't switch it on, an admin does, and then it runs as him
	marie.do("PUT", "/api/v1/teams/WEB/test-steps", map[string]any{"auto": true}, 403, nil)
	var set teamTestStepsOut
	alex.do("PUT", "/api/v1/teams/WEB/test-steps", map[string]any{"auto": true}, 200, &set)
	if !set.Auto || set.AutoBy == nil || *set.AutoBy != alex.user.ID || set.AutoByName != "Alex" || set.Guide == "" {
		t.Fatalf("settings: %+v", set)
	}
	marie.do("POST", "/api/v1/issues/WEB-1/test-steps/write", map[string]any{"note": "Shorter please"}, 202, &out)
	if out.TestSteps.State != "writing" || out.TestSteps.Body != ts.Body {
		t.Fatalf("a new writing must keep the steps there: %+v", out.TestSteps)
	}
	asked = ai.asked()
	if text, _ := asked[1]["text"].(string); !strings.Contains(text, "The steps it has now") || !strings.Contains(text, "Decline one → it is gone.") || !strings.Contains(text, "Shorter please") {
		t.Errorf("the second prompt misses the steps there or the note:\n%s", text)
	}
	// it says no steps: failed, the old ones stay
	ai.say("d2", stepsAnswer{Status: "idle", Answer: "Which page do you mean?"})
	waitFor(t, "the failure", func() bool {
		marie.do("GET", "/api/v1/issues/WEB-1/test-steps", nil, 200, &out)
		return out.TestSteps.State == "failed"
	})
	if out.TestSteps.Body != ts.Body || !strings.Contains(out.TestSteps.Error, "wrote no steps") {
		t.Errorf("failed: %+v", out.TestSteps)
	}

	// by hand: corrected, then taken away
	marie.do("PUT", "/api/v1/issues/WEB-1/test-steps", map[string]any{"body": "1. Open Questions → the list shows.\r\n2. Decline one → it is gone at once.  "}, 200, &out)
	if out.TestSteps.Source != "person" || *out.TestSteps.WrittenBy != marie.user.ID || out.TestSteps.State != "" || out.TestSteps.Error != "" || strings.Contains(out.TestSteps.Body, "\r") {
		t.Errorf("edited: %+v", out.TestSteps)
	}
	marie.do("PUT", "/api/v1/issues/WEB-1/test-steps", map[string]any{"body": strings.Repeat("x", testStepsMax+1)}, 400, nil)
	marie.do("PUT", "/api/v1/issues/WEB-1/test-steps", map[string]any{"body": "  "}, 200, &out)
	if out.TestSteps != nil {
		t.Errorf("removed: %+v", out.TestSteps)
	}

	// stopping a writing
	alex.do("POST", "/api/v1/issues/WEB-1/test-steps/write", map[string]any{}, 202, nil)
	alex.do("POST", "/api/v1/issues/WEB-1/test-steps/stop", nil, 200, &out)
	if out.TestSteps == nil || out.TestSteps.State != "failed" || out.TestSteps.Error != "Stopped" {
		t.Errorf("stopped: %+v", out.TestSteps)
	}
	if g := ai.gone(); len(g) != 1 || g[0] != "d3" {
		t.Errorf("a stopped writing's conversation must end too: %v", g)
	}
	// what it says afterwards is not taken
	ai.say("d3", stepsAnswer{Status: "idle", Answer: "## How to test WEB-1\n\n**Steps**\n1. late → ignored"})
	time.Sleep(60 * time.Millisecond)
	alex.do("GET", "/api/v1/issues/WEB-1/test-steps", nil, 200, &out)
	if out.TestSteps.Body != "" {
		t.Errorf("a stopped writing still wrote: %+v", out.TestSteps)
	}

	// Pocket AI refuses to start: failed with its words
	ai.mu.Lock()
	ai.refuse = 403
	ai.mu.Unlock()
	alex.do("POST", "/api/v1/issues/WEB-1/test-steps/write", map[string]any{}, 502, &e)
	if !strings.Contains(e.Error, "not allowed you to run agents") {
		t.Errorf("refused start: %q", e.Error)
	}
	alex.do("GET", "/api/v1/issues/WEB-1/test-steps", nil, 200, &out)
	if out.TestSteps.State != "failed" {
		t.Errorf("after a refused start: %+v", out.TestSteps)
	}
}

func TestTestStepsByThemselves(t *testing.T) {
	s, h := apiServer(t)
	s.stepsPoll = 15 * time.Millisecond
	ctx := context.Background()
	alex := person(t, s, h, "alex@example.com", "Alex", "admin")
	marie := person(t, s, h, "marie@example.com", "Marie", "member")
	var team store.Team
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Web", "key": "WEB", "preset": "software"}, 201, &team)
	alex.do("POST", "/api/v1/teams/WEB/members", map[string]any{"user_id": marie.user.ID, "role": "member"}, 200, nil)
	alex.do("PUT", "/api/v1/teams/WEB/releases/settings", map[string]any{"enabled": true, "repo": "acme/app", "testers": []int64{marie.user.ID}}, 200, nil)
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
	for _, title := range []string{"One", "Two", "Three", "Not done", "Not tested"} {
		body := map[string]any{"team_id": team.ID, "title": title}
		if title != "Not done" {
			body["state_id"] = done
		}
		alex.do("POST", "/api/v1/issues", body, 201, nil)
	}
	for _, id := range []string{"WEB-1", "WEB-2", "WEB-3"} {
		alex.do("PUT", "/api/v1/issues/"+id+"/release", map[string]any{"tested": true}, 200, nil)
	}
	alex.do("PUT", "/api/v1/issues/WEB-4/release", map[string]any{"handed_over": true}, 200, nil) // handed over, not built: nothing to test

	// switching it on needs a Pocket AI that works for the team
	var e struct{ Error string }
	alex.do("PUT", "/api/v1/teams/WEB/test-steps", map[string]any{"auto": true}, 400, &e)
	if !strings.Contains(e.Error, "with your Pocket AI") {
		t.Errorf("switch on without Pocket AI: %q", e.Error)
	}
	now := time.Now()
	s.testStepsJob(ctx, now) // off: nothing
	ai := newStepsAI(t)
	connectAI(t, s, alex.user.ID, ai.srv.URL)
	alex.do("PUT", "/api/v1/teams/WEB/ai", map[string]any{"cwd": "/work/web"}, 200, nil)
	s.testStepsJob(ctx, now)
	if n := len(ai.asked()); n != 0 {
		t.Fatalf("written while switched off: %d", n)
	}
	alex.do("PUT", "/api/v1/teams/WEB/test-steps", map[string]any{"auto": true}, 200, nil)

	// two at a time, the issues that wait for a user test only
	s.testStepsJob(ctx, now)
	s.testStepsJob(ctx, now)
	asked := ai.asked()
	if len(asked) != testStepsAtOnce {
		t.Fatalf("started: %d, want %d", len(asked), testStepsAtOnce)
	}
	refs := map[string]bool{}
	for _, a := range asked {
		refs[a["ref"].(string)] = true
	}
	if refs["WEB-4"] || refs["WEB-5"] {
		t.Fatalf("wrote steps for issues the testers don't have: %v", refs)
	}
	var view struct {
		ToTest []shipRow `json:"to_test"`
	}
	marie.do("GET", "/api/v1/teams/WEB/releases", nil, 200, &view)
	writing := 0
	for _, x := range view.ToTest {
		if x.TestSteps == "writing" {
			writing++
		}
	}
	if writing != 2 {
		t.Errorf("rows that say writing: %d of %d", writing, len(view.ToTest))
	}

	// one is written: its conversation goes (nobody asked for it), the next starts
	ai.say("d1", stepsAnswer{Status: "idle", Answer: "## How to test it\n\n**Steps**\n1. Open it → it works"})
	waitFor(t, "the first steps", func() bool { return len(ai.gone()) == 1 })
	if ai.gone()[0] != "d1" {
		t.Errorf("deleted: %v", ai.gone())
	}
	s.testStepsJob(ctx, now)
	if n := len(ai.asked()); n != 3 {
		t.Fatalf("after one finished: %d started", n)
	}
	// the second fails: not tried again at once, tried again half an hour later, three times at most
	ai.say("d2", stepsAnswer{Status: "error"})
	ai.say("d3", stepsAnswer{Status: "idle", Answer: "## How to test it\n\n**Steps**\n1. Open it → it works"})
	waitFor(t, "the others to end", func() bool { return s.store.TeamTestStepsWriting(ctx, team.ID) == 0 })
	s.testStepsJob(ctx, now)
	if n := len(ai.asked()); n != 3 {
		t.Fatalf("a failed one was tried again at once: %d", n)
	}
	for try := 2; try <= testStepsTries; try++ {
		s.testStepsJob(ctx, now.Add(time.Duration(try)*testStepsRetry+time.Minute))
		if n := len(ai.asked()); n != 2+try {
			t.Fatalf("try %d: %d started", try, n)
		}
		ai.say(fmt.Sprintf("d%d", 2+try), stepsAnswer{Status: "error"})
		waitFor(t, "the try to end", func() bool { return s.store.TeamTestStepsWriting(ctx, team.ID) == 0 })
	}
	s.testStepsJob(ctx, now.Add(24*time.Hour))
	if n := len(ai.asked()); n != 2+testStepsTries {
		t.Fatalf("tried more than %d times: %d started", testStepsTries, n)
	}
	// the rows say where each stands
	marie.do("GET", "/api/v1/teams/WEB/releases", nil, 200, &view)
	states2 := map[string]int{}
	for _, x := range view.ToTest {
		states2[x.TestSteps]++
	}
	if states2["ready"] != 2 || states2["failed"] != 1 {
		t.Errorf("rows: %v", states2)
	}
}
