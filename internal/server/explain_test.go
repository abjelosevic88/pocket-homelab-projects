package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// Explain runs in the background; its answer becomes the person's private note, once.
func TestExplainBecomesANote(t *testing.T) {
	s, h := apiServer(t)
	alex := person(t, s, h, "alex@example.com", "Alex", "admin")
	var team store.Team
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Web", "key": "web", "preset": "software"}, 201, &team)
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": team.ID, "title": "Fix login", "description": "Login fails on Safari."}, 201, nil)
	alex.do("PUT", "/api/v1/teams/WEB/ai", map[string]any{"cwd": "~/Projects/web"}, 200, nil)

	var mu sync.Mutex
	status, drafts, notes := "running", []map[string]any{}, []map[string]string{}
	ai := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "POST" && r.URL.Path == "/api/v1/link/drafts":
			var body map[string]any
			json.NewDecoder(r.Body).Decode(&body)
			drafts = append(drafts, body)
			w.WriteHeader(201)
			json.NewEncoder(w).Encode(map[string]string{"id": "d9", "url": "https://ai.example/t/t9", "status": "running"})
		case r.URL.Path == "/api/v1/link/threads":
			json.NewEncoder(w).Encode([]map[string]any{{"draft_id": "d9", "thread_id": "t9", "title": "WEB-1 · Fix login", "status": status, "url": "https://ai.example/t/t9"}})
		case r.URL.Path == "/api/v1/link/drafts/d9/answer":
			json.NewEncoder(w).Encode(map[string]string{"status": status, "answer": "# WEB-1 in plain words\n\nLogin breaks on Safari."})
		default:
			w.Write([]byte(`[]`))
		}
	}))
	defer ai.Close()
	nb := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "POST" && r.URL.Path == "/api/v1/notes" {
			var body map[string]string
			json.NewDecoder(r.Body).Decode(&body)
			notes = append(notes, body)
			w.WriteHeader(201)
			w.Write([]byte(`{"id":41}`))
			return
		}
		w.Write([]byte(`[]`))
	}))
	defer nb.Close()
	connectAI(t, s, alex.user.ID, ai.URL)
	for k, v := range map[string]string{"app.mode.notes": modeDirect, "app.url.notes": nb.URL, "app.token.notes": "pnt_test"} {
		if err := s.store.SetUserSetting(context.Background(), alex.user.ID, k, v); err != nil {
			t.Fatal(err)
		}
	}

	var started struct {
		URL        string `json:"url"`
		Background bool   `json:"background"`
	}
	alex.do("POST", "/api/v1/issues/WEB-1/code", map[string]any{"action": "explain"}, 201, &started)
	if !started.Background || len(drafts) != 1 || drafts[0]["start"] != true {
		t.Fatalf("explain start: %+v %+v", started, drafts)
	}

	var codes struct {
		Threads []codeThread `json:"threads"`
	}
	alex.do("GET", "/api/v1/issues/WEB-1/code", nil, 200, &codes)
	if len(notes) != 0 || len(codes.Threads) != 1 || codes.Threads[0].Action != "Explain" || codes.Threads[0].NoteURL != "" {
		t.Fatalf("still running: %+v notes %+v", codes.Threads, notes)
	}

	mu.Lock()
	status = "idle"
	mu.Unlock()
	alex.do("GET", "/api/v1/issues/WEB-1/code", nil, 200, &codes)
	if len(notes) != 1 || codes.Threads[0].NoteURL != nb.URL+"/note/41" {
		t.Fatalf("done: %+v notes %+v", codes.Threads, notes)
	}
	n := notes[0]
	if n["title"] != "WEB-1 explained" || !strings.HasPrefix(n["content"], "# WEB-1 in plain words") || !strings.Contains(n["content"], "](") || !strings.Contains(n["content"], "/issue/WEB-1)") {
		t.Fatalf("note: %+v", n)
	}
	// saved once
	alex.do("GET", "/api/v1/issues/WEB-1/code", nil, 200, &codes)
	if len(notes) != 1 || codes.Threads[0].NoteURL == "" {
		t.Fatalf("saved twice: %+v", notes)
	}
}
