package server

import (
	"testing"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

func TestParseDeclaredFlag(t *testing.T) {
	for body, want := range map[string]string{
		"## Summary\nFixes it.\n\nFeature flag: `MEETINGS_ENABLED`\n": "MEETINGS_ENABLED",
		"- **Feature flag:** MEETING_ATHENA_TODOS_ENABLED (dev only)": "MEETING_ATHENA_TODOS_ENABLED",
		"Feature flag: none":                      "-",
		"feature-flag = None, it's a bug fix":     "-",
		"Feature flag: n/a":                       "-",
		"Feature flag: -":                         "-",
		"Feature flag: FLAG_NAME or none":         "",
		"Feature flag: <FLAG_NAME or none>":       "",
		"No flag line here, but MEETINGS_ENABLED": "",
		"": "",
		"Feature flags: NEW_UI_ENABLED, OTHER_ENABLED": "NEW_UI_ENABLED",
	} {
		if got := parseDeclaredFlag(body); got != want {
			t.Errorf("%q: got %q, want %q", body, got, want)
		}
	}
}

// A pull request's "Feature flag:" line wins over the flags found in its
// code; "none" says it has none; the Feature flags panel lists each flag's
// issues (also those not done yet) and those in the next push.
func TestDeclaredFlagAndFlagIssues(t *testing.T) {
	releaseAsync = false
	defer func() { releaseAsync = true }()
	s, h := apiServer(t)
	alex := person(t, s, h, "alex@example.com", "Alex", "admin")
	var team store.Team
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Web", "key": "WEB", "preset": "software"}, 201, &team)
	alex.do("PUT", "/api/v1/teams/WEB/releases/settings", map[string]any{"enabled": true, "repo": "acme/app", "flag_envs": []map[string]any{
		{"name": "Development", "files": []string{".env.dev"}}, {"name": "Production", "files": []string{".env.prod"}, "prod": true}}}, 200, nil)
	if _, err := s.store.DB.Exec(`UPDATE team_releases SET since = '2000-01-01'`); err != nil {
		t.Fatal(err)
	}
	now := store.Now()
	for _, f := range []struct {
		env, name string
		v         int
	}{{"Development", "MEETINGS_ENABLED", 1}, {"Production", "MEETINGS_ENABLED", 0}, {"Development", "SEARCH_ENABLED", 1}, {"Production", "SEARCH_ENABLED", 1}} {
		if _, err := s.store.DB.Exec(`INSERT INTO feature_flags (team_id, env, name, value, file, changed_at, seen_at) VALUES (?,?,?,?,?,?,?)`, team.ID, f.env, f.name, f.v, ".env", now, now); err != nil {
			t.Fatal(err)
		}
	}
	var states []store.State
	alex.do("GET", "/api/v1/teams/WEB/states", nil, 200, &states)
	var done, started int64
	for _, x := range states {
		if x.Type == "completed" && done == 0 {
			done = x.ID
		}
		if x.Type == "started" && started == 0 {
			started = x.ID
		}
	}
	issue := func(title string, state int64, pr string) store.Issue {
		var is store.Issue
		alex.do("POST", "/api/v1/issues", map[string]any{"team_id": team.ID, "title": title}, 201, &is)
		alex.do("PATCH", "/api/v1/issues/"+is.Identifier, map[string]any{"state_id": state}, 200, nil)
		if c := alex.status("POST", "/api/v1/issues/"+is.Identifier+"/pull-requests", map[string]any{"url": "https://github.com/acme/app/pull/" + pr}); c >= 300 {
			t.Fatalf("link PR: %d", c)
		}
		return is
	}
	said := issue("Meetings", done, "41")      // code uses SEARCH_ENABLED, description says MEETINGS_ENABLED
	none := issue("Typo", done, "42")          // code uses SEARCH_ENABLED, description says none
	found := issue("Search", done, "43")       // code only
	wip := issue("Meetings v2", started, "44") // not done yet: listed with its flag
	for _, p := range []struct {
		n        int
		declared string
	}{{41, "MEETINGS_ENABLED"}, {42, "-"}, {43, ""}, {44, "MEETINGS_ENABLED"}} {
		if _, err := s.store.DB.Exec(`INSERT INTO pr_flags (team_id, repo, number, tokens, env, read_at, error, declared, body_read) VALUES (?, 'acme/app', ?, '{"SEARCH_ENABLED":2}', '[]', ?, '', ?, 1)`, team.ID, p.n, now, p.declared); err != nil {
			t.Fatal(err)
		}
	}
	var v struct {
		Waiting []shipRow `json:"waiting"`
		Flags   struct {
			List []struct {
				Name   string  `json:"name"`
				Issues []int64 `json:"issues"`
				Next   []int64 `json:"next"`
			} `json:"list"`
			Open []struct {
				ID       int64  `json:"id"`
				Flag     string `json:"flag"`
				FlagFrom string `json:"flag_from"`
			} `json:"open"`
		} `json:"flags"`
	}
	alex.do("GET", "/api/v1/teams/WEB/releases", nil, 200, &v)
	got := map[int64]shipRow{}
	for _, x := range v.Waiting {
		got[x.ID] = x
	}
	if x := got[said.ID]; x.Flag != "MEETINGS_ENABLED" || x.FlagFrom != "pr-said" {
		t.Fatalf("stated flag: %q %q", x.Flag, x.FlagFrom)
	}
	if x := got[none.ID]; x.Flag != "" || x.FlagFrom != "pr-none" {
		t.Fatalf("stated none: %q %q", x.Flag, x.FlagFrom)
	}
	if x := got[found.ID]; x.Flag != "SEARCH_ENABLED" || x.FlagFrom != "pr" {
		t.Fatalf("found flag: %q %q", x.Flag, x.FlagFrom)
	}
	if len(v.Flags.Open) != 1 || v.Flags.Open[0].ID != wip.ID || v.Flags.Open[0].Flag != "MEETINGS_ENABLED" {
		t.Fatalf("open issues: %+v", v.Flags.Open)
	}
	for _, f := range v.Flags.List {
		if f.Name == "MEETINGS_ENABLED" && len(f.Issues) != 2 {
			t.Fatalf("meetings issues: %v", f.Issues)
		}
		if f.Name == "SEARCH_ENABLED" && (len(f.Issues) != 1 || f.Issues[0] != found.ID) {
			t.Fatalf("search issues: %v", f.Issues)
		}
	}
}
