package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// fakePanels answers Pocket AI's panel link (and an empty conversation list).
type fakePanels struct {
	mu      sync.Mutex
	started []map[string]any
	status  string
	gone    bool
	asked   int
	deleted int
}

func (f *fakePanels) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "POST" && r.URL.Path == "/api/v1/link/panels":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			f.started = append(f.started, body)
			w.WriteHeader(201)
			json.NewEncoder(w).Encode(map[string]any{"id": "p1", "kind": body["kind"], "title": body["title"], "status": "draft", "url": "/panels?draft=p1"})
		case r.Method == "DELETE" && r.URL.Path == "/api/v1/link/panels/p1":
			f.deleted++
			w.WriteHeader(204)
		case r.Method == "GET" && r.URL.Path == "/api/v1/link/panels/p1":
			f.asked++
			if f.gone {
				w.WriteHeader(404)
				w.Write([]byte(`{"error":"not found"}`))
				return
			}
			u := "/panels/p1"
			if f.status == "draft" {
				u = "/panels?draft=p1"
			}
			json.NewEncoder(w).Encode(map[string]any{"id": "p1", "status": f.status, "url": u})
		case r.Method == "GET" && (r.URL.Path == "/api/v1/link/threads" || r.URL.Path == "/api/v1/link/worktrees"):
			w.Write([]byte(`[]`))
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestIssuePanels(t *testing.T) {
	s, h := apiServer(t)
	alex := person(t, s, h, "alex@example.com", "Alex", "admin")
	var team store.Team
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Web", "key": "web", "preset": "software"}, 201, &team)
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": team.ID, "title": "Faster sync", "description": "Sync takes a minute on big boards."}, 201, nil)
	alex.do("POST", "/api/v1/issues/WEB-1/comments", map[string]any{"body": "Mostly the first load."}, 201, nil)

	ai := &fakePanels{status: "running"}
	srv := ai.server(t)
	connectAI(t, s, alex.user.ID, srv.URL)

	if code, body := alex.raw("POST", "/api/v1/issues/WEB-1/panel", "application/json", []byte(`{"kind":"debate"}`)); code != 400 || !strings.Contains(string(body), "plan, brainstorm, council or review") {
		t.Fatalf("unknown kind: %d %s", code, body)
	}

	// no code folder: the panel reads the issue only
	var started struct{ URL, PanelID, Title string }
	alex.do("POST", "/api/v1/issues/WEB-1/panel", map[string]any{"kind": "plan", "note": "Keep it to one release."}, 201, &started)
	if started.URL != srv.URL+"/panels?draft=p1" || ai.started[0]["draft"] != true {
		t.Fatalf("started: %+v", started)
	}
	p := ai.started[0]
	q, m := p["question"].(string), p["material"].(string)
	if p["kind"] != "ask" || p["title"] != "Plan: WEB-1 Faster sync" || p["cwd"] != nil || strings.Contains(q, "working folder") ||
		!strings.Contains(q, "Write a plan to get WEB-1 (Faster sync) done") || !strings.Contains(q, "Keep it to one release.") {
		t.Fatalf("plan panel: %+v", p)
	}
	if p["ref"] != "WEB-1" || p["ref_url"] != "https://projects.example/issue/WEB-1" || !strings.Contains(p["system"].(string), "Started from a panel") ||
		!strings.Contains(p["system"].(string), `workspace "projects.example"`) {
		t.Fatalf("issue link: ref %v url %v system %v", p["ref"], p["ref_url"], p["system"])
	}
	for _, want := range []string{"WEB-1: Faster sync", "Sync takes a minute on big boards.", "Mostly the first load."} {
		if !strings.Contains(m, want) {
			t.Fatalf("material misses %q:\n%s", want, m)
		}
	}

	// with the team's code folder: they may look at it, unless told not to
	alex.do("PUT", "/api/v1/teams/WEB/ai", map[string]any{"cwd": "~/Projects/web"}, 200, nil)
	alex.do("POST", "/api/v1/issues/WEB-1/panel", map[string]any{"kind": "council"}, 201, nil)
	if p := ai.started[1]; p["kind"] != "council" || p["cwd"] != "~/Projects/web" || !strings.Contains(p["question"].(string), "Do not change any files") {
		t.Fatalf("council panel: %+v", p)
	}
	alex.do("POST", "/api/v1/issues/WEB-1/panel", map[string]any{"kind": "brainstorm", "code": false}, 201, nil)
	if p := ai.started[2]; p["kind"] != "brainstorm" || p["cwd"] != nil {
		t.Fatalf("brainstorm without code: %+v", p)
	}

	// a PR review needs a pull request; Pocket AI gets its address to read
	if code, body := alex.raw("POST", "/api/v1/issues/WEB-1/panel", "application/json", []byte(`{"kind":"review"}`)); code != 400 || !strings.Contains(string(body), "pull request") {
		t.Fatalf("review without a PR: %d %s", code, body)
	}
	alex.do("POST", "/api/v1/issues/WEB-1/pull-requests", map[string]any{"url": "https://github.com/acme/web/pull/12"}, 201, nil)
	alex.do("POST", "/api/v1/issues/WEB-1/panel", map[string]any{"kind": "review"}, 201, nil)
	if p := ai.started[3]; p["kind"] != "review" || len(p["prs"].([]any)) != 1 || p["prs"].([]any)[0] != "https://github.com/acme/web/pull/12" ||
		!strings.Contains(p["question"].(string), "pull request(s) in the material implement WEB-1") {
		t.Fatalf("review panel: %+v", p)
	}

	// a draft until the person starts it in Pocket AI
	ai.status = "draft"
	var drafts struct {
		Threads []codeThread `json:"threads"`
	}
	alex.do("GET", "/api/v1/issues/WEB-1/code", nil, 200, &drafts)
	if len(drafts.Threads) != 1 || drafts.Threads[0].Status != "draft" {
		t.Fatalf("draft: %+v", drafts.Threads)
	}
	ai.status = "running"

	// listed with the conversations while it runs, then as done without asking again
	var codes struct {
		Threads []codeThread `json:"threads"`
	}
	alex.do("GET", "/api/v1/issues/WEB-1/code", nil, 200, &codes)
	if len(codes.Threads) != 1 || !codes.Threads[0].Panel || codes.Threads[0].Status != "running" || codes.Threads[0].DraftID != "panel:p1" ||
		!strings.HasPrefix(codes.Threads[0].Action, "Panel · ") || codes.Threads[0].URL != srv.URL+"/panels/p1" {
		t.Fatalf("listed: %+v", codes.Threads)
	}
	ai.status = "done"
	alex.do("GET", "/api/v1/issues/WEB-1/code", nil, 200, &codes)
	asked := ai.asked
	alex.do("GET", "/api/v1/issues/WEB-1/code", nil, 200, &codes)
	if codes.Threads[0].Status != "idle" || ai.asked != asked {
		t.Fatalf("done: %+v (asked %d → %d)", codes.Threads, asked, ai.asked)
	}

	// removing it from the issue leaves Pocket AI alone
	alex.do("POST", "/api/v1/issues/WEB-1/code/panel%3Ap1/unlink", nil, 204, nil) // as the web app sends it
	alex.do("GET", "/api/v1/issues/WEB-1/code", nil, 200, &codes)
	if len(codes.Threads) != 0 {
		t.Fatalf("after unlink: %+v", codes.Threads)
	}

	// Delete throws it away in Pocket AI too
	alex.do("POST", "/api/v1/issues/WEB-1/panel", map[string]any{"kind": "plan"}, 201, nil)
	alex.do("DELETE", "/api/v1/issues/WEB-1/code/panel%3Ap1", nil, 204, nil)
	alex.do("GET", "/api/v1/issues/WEB-1/code", nil, 200, &codes)
	if ai.deleted != 1 || len(codes.Threads) != 0 {
		t.Fatalf("after delete: %d deleted, %+v", ai.deleted, codes.Threads)
	}

	// one deleted in Pocket AI drops off
	ai.status = "running"
	alex.do("POST", "/api/v1/issues/WEB-1/panel", map[string]any{"kind": "plan"}, 201, nil)
	ai.gone = true
	alex.do("GET", "/api/v1/issues/WEB-1/code", nil, 200, &codes)
	if len(codes.Threads) != 0 {
		t.Fatalf("deleted panel still listed: %+v", codes.Threads)
	}
}
