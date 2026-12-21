package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// User testing and feature flags: Ready to announce needs the engineer's and
// a user tester's tick and a flag that is on in production; flags are read
// from the env files per environment; an issue's flag comes from its pull
// request, by hand, or from its epic; testers are reminded on day 6 of 7.
func TestReleaseTestingAndFlags(t *testing.T) {
	releaseAsync = false
	defer func() { releaseAsync = true }()
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	shared := "# shared\nMEETINGS_ENABLED=\"false\"\nWORKFLOWS_ENABLED=\"true\"\n# OLD_ENABLED=\"true\"\nAPI_URL=https://x\n"
	devEnv := "MEETINGS_ENABLED=\"true\"\nNEW_UI_ENABLED=true\n"
	prodEnv := "NEW_UI_ENABLED=\"false\"\n"
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		file := func(text string) {
			w.Write([]byte(`{"type":"file","encoding":"base64","content":"` + b64(text) + `"}`))
		}
		ref := r.URL.Query().Get("ref")
		switch {
		case r.URL.Path == "/graphql":
			w.Write([]byte(`{"data":{"repository":{"object":{"blame":{"ranges":[{"startingLine":1,"endingLine":50,"commit":{"committedDate":"2026-11-01T10:00:00Z"}}]}}}}}`))
		case strings.HasSuffix(r.URL.Path, "/contents/.env.shared.template"):
			file(shared)
		case strings.HasSuffix(r.URL.Path, "/contents/.env.dev.template") && ref == "development":
			file(devEnv)
		case strings.HasSuffix(r.URL.Path, "/contents/.env.prod.template") && ref == "v1.0.0":
			file(prodEnv)
		case strings.HasSuffix(r.URL.Path, "/contents/") || strings.HasSuffix(r.URL.Path, "/contents"):
			w.Write([]byte(`[{"name":".env.shared.template","type":"file"},{"name":".env.dev.template","type":"file"},{"name":".env.prod.template","type":"file"},{"name":".env.local.template","type":"file"},{"name":"src","type":"dir"}]`))
		case strings.HasSuffix(r.URL.Path, "/pulls/21/files"):
			w.Write([]byte(`[{"filename":"src/meetings.ts","patch":"@@ -1 +1 @@\n-old\n+if (env.MEETINGS_ENABLED) { start() }\n+const X = env.API_URL"},
				{"filename":"src/other.ts","patch":"+ MEETINGS_ENABLED && WORKFLOWS_ENABLED"}]`))
		case strings.HasSuffix(r.URL.Path, "/pulls/22/files"):
			w.Write([]byte(`[{"filename":".env.dev.template","patch":"+NEW_UI_ENABLED=true"},{"filename":"src/ui.ts","patch":"+ if (MEETINGS_ENABLED) x\n+ if (MEETINGS_ENABLED) y"}]`))
		case strings.HasSuffix(r.URL.Path, "/releases/latest"):
			w.Write([]byte(`{"tag_name":"v1.0.0","published_at":"2026-12-01T10:00:00Z"}`))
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
	arno := person(t, s, h, "arno@example.com", "Arno", "member")
	var team store.Team
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Web", "key": "WEB", "preset": "software"}, 201, &team)
	alex.do("POST", "/api/v1/teams/WEB/members", map[string]any{"user_id": marie.user.ID, "role": "member"}, 200, nil)
	alex.do("POST", "/api/v1/teams/WEB/members", map[string]any{"user_id": arno.user.ID, "role": "member"}, 200, nil)
	alex.do("PUT", "/api/v1/teams/WEB/git-token", map[string]any{"github_token": "ghp_test"}, 200, nil)
	alex.do("PUT", "/api/v1/teams/WEB/releases/settings", map[string]any{"enabled": true, "repo": "acme/app", "branch": "development"}, 200, nil)

	// the environments are guessed from the repository's env files
	var sug struct {
		Envs []flagEnv `json:"envs"`
	}
	alex.do("GET", "/api/v1/teams/WEB/releases/flags/suggest", nil, 200, &sug)
	if len(sug.Envs) != 2 || sug.Envs[0].Prod || !sug.Envs[1].Prod || len(sug.Envs[1].Files) != 2 || sug.Envs[1].Files[0] != ".env.shared.template" {
		t.Fatalf("suggested envs: %+v", sug.Envs)
	}
	if c := arno.status("PUT", "/api/v1/teams/WEB/releases/settings", map[string]any{"testers": []int64{marie.user.ID}}); c != 403 {
		t.Fatalf("member set testers: %d", c)
	}
	if c := alex.status("PUT", "/api/v1/teams/WEB/releases/settings", map[string]any{"flag_envs": []map[string]any{{"name": "Dev", "files": []string{"../etc/passwd"}}}}); c != 400 {
		t.Fatalf("bad file path: %d", c)
	}
	alex.do("PUT", "/api/v1/teams/WEB/releases/settings", map[string]any{"testers": []int64{marie.user.ID}, "flag_envs": []map[string]any{
		{"name": "Development", "files": []string{".env.shared.template", ".env.dev.template"}},
		{"name": "Production", "files": []string{".env.shared.template", ".env.prod.template"}, "prod": true},
	}}, 200, nil)
	alex.do("POST", "/api/v1/teams/WEB/releases/flags/read", map[string]any{}, 200, nil)
	if _, err := s.store.DB.Exec(`UPDATE team_releases SET since = '2000-01-01'`); err != nil {
		t.Fatal(err)
	}
	st := s.releaseSettingsOf(context.Background(), team.ID)
	flags := s.flagStates(context.Background(), team.ID, st.FlagEnvs)
	if f := flags["MEETINGS_ENABLED"]; f == nil || f.Dev != "on" || f.Prod != "off" || f.BehindSince == "" {
		t.Fatalf("meetings flag: %+v", f)
	}
	if f := flags["WORKFLOWS_ENABLED"]; f == nil || f.Dev != "on" || f.Prod != "on" {
		t.Fatalf("workflows flag: %+v", f)
	}
	if f := flags["NEW_UI_ENABLED"]; f == nil || f.Dev != "on" || f.Prod != "off" {
		t.Fatalf("new ui flag: %+v", f)
	}
	if flags["OLD_ENABLED"] != nil || flags["API_URL"] != nil {
		t.Fatal("a commented line or a non-boolean counted as a flag")
	}

	var states []store.State
	alex.do("GET", "/api/v1/teams/WEB/states", nil, 200, &states)
	var done int64
	for _, x := range states {
		if x.Type == "completed" && done == 0 {
			done = x.ID
		}
	}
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
	var epic store.Issue
	alex.do("POST", "/api/v1/issues", planned(map[string]any{"team_id": team.ID, "title": "Meetings", "is_epic": true}), 201, &epic)
	meet := issue("Meetings page", nil)                                       // PR #21 uses MEETINGS_ENABLED (and others)
	ui := issue("New UI", nil)                                                // PR #22 adds NEW_UI_ENABLED to an env file
	plain := issue("Typo", nil)                                               // no PR, no flag
	inEpic := issue("Meeting notes", map[string]any{"epic": epic.Identifier}) // takes the epic's flag
	for _, l := range []struct {
		is store.Issue
		n  string
	}{{meet, "21"}, {ui, "22"}} {
		if c := alex.status("POST", "/api/v1/issues/"+l.is.Identifier+"/pull-requests", map[string]any{"url": "https://github.com/acme/app/pull/" + l.n}); c >= 300 {
			t.Fatalf("link PR: %d", c)
		}
	}
	s.readPRFlags(context.Background(), &team, 10)
	alex.do("PUT", "/api/v1/issues/"+epic.Identifier+"/release", map[string]any{"flag_mode": "set", "flag": "WORKFLOWS_ENABLED"}, 200, nil)

	// all four are live and engineer tested
	var rid int64
	if err := s.store.DB.QueryRow(`INSERT INTO releases (team_id, repo, version, published_at, created_at) VALUES (?, 'acme/app', 'v1.0.0', '2026-12-01T10:00:00Z', ?) RETURNING id`, team.ID, store.Now()).Scan(&rid); err != nil {
		t.Fatal(err)
	}
	for _, is := range []store.Issue{meet, ui, plain, inEpic} {
		if _, err := s.store.DB.Exec(`INSERT INTO issue_ship (issue_id, release_id, updated_at) VALUES (?,?,?)`, is.ID, rid, store.Now()); err != nil {
			t.Fatal(err)
		}
		arno.do("PUT", "/api/v1/issues/"+is.Identifier+"/release", map[string]any{"tested": true}, 200, nil)
	}
	type view struct {
		Ready   []shipRow            `json:"ready"`
		FlagOff []shipRow            `json:"flag_off"`
		ToTest  []shipRow            `json:"to_test"`
		Tests   map[string]*testInfo `json:"tests"`
		Waiting []shipRow            `json:"waiting"`
		Flags   struct {
			List []struct {
				Name   string  `json:"name"`
				Issues []int64 `json:"issues"`
			} `json:"list"`
		} `json:"flags"`
	}
	get := func() view {
		var v view
		alex.do("GET", "/api/v1/teams/WEB/releases", nil, 200, &v)
		return v
	}
	byID := func(list []shipRow, id int64) *shipRow {
		for i := range list {
			if list[i].ID == id {
				return &list[i]
			}
		}
		return nil
	}
	v := get()
	// nothing is ready: Marie hasn't tested anything
	if len(v.Ready) != 0 || len(v.FlagOff) != 0 || len(v.ToTest) != 4 {
		t.Fatalf("before user tests: ready %d, flag off %d, to test %d", len(v.Ready), len(v.FlagOff), len(v.ToTest))
	}
	if x := byID(v.ToTest, meet.ID); x == nil || x.Flag != "MEETINGS_ENABLED" || x.FlagFrom != "pr" || x.FlagState == nil || x.FlagState.Prod != "off" {
		t.Fatalf("meetings issue flag: %+v", x)
	}
	if x := byID(v.ToTest, ui.ID); x == nil || x.Flag != "NEW_UI_ENABLED" {
		t.Fatalf("a flag added to an env file wins over a more used one: %+v", x)
	}
	if x := byID(v.ToTest, inEpic.ID); x == nil || x.Flag != "WORKFLOWS_ENABLED" || x.FlagFrom != "epic" || x.EpicIdent != epic.Identifier {
		t.Fatalf("epic's flag: %+v", x)
	}
	if x := byID(v.ToTest, plain.ID); x == nil || x.Flag != "" {
		t.Fatalf("no flag: %+v", x)
	}
	// only user testers tick User tested
	if c := arno.status("PUT", "/api/v1/issues/"+plain.Identifier+"/release", map[string]any{"user_tested": true}); c != 403 {
		t.Fatalf("non-tester ticked user tested: %d", c)
	}
	for _, is := range []store.Issue{meet, ui, plain, inEpic} {
		marie.do("PUT", "/api/v1/issues/"+is.Identifier+"/release", map[string]any{"user_tested": true}, 200, nil)
	}
	v = get()
	// ready: the ones users can see; behind a flag: the ones whose flag is off in production
	if len(v.Ready) != 2 || byID(v.Ready, plain.ID) == nil || byID(v.Ready, inEpic.ID) == nil {
		t.Fatalf("ready: %+v", v.Ready)
	}
	if len(v.FlagOff) != 2 || byID(v.FlagOff, meet.ID) == nil || byID(v.FlagOff, ui.ID) == nil {
		t.Fatalf("behind a flag: %+v", v.FlagOff)
	}
	// a flag set by hand, then No flag: it is ready
	alex.do("PUT", "/api/v1/issues/"+meet.Identifier+"/release", map[string]any{"flag_mode": "set", "flag": "WORKFLOWS_ENABLED"}, 200, nil)
	if c := alex.status("PUT", "/api/v1/issues/"+meet.Identifier+"/release", map[string]any{"flag_mode": "set", "flag": "bad name"}); c != 400 {
		t.Fatalf("bad flag name: %d", c)
	}
	alex.do("PUT", "/api/v1/issues/"+ui.Identifier+"/release", map[string]any{"flag_mode": "none"}, 200, nil)
	v = get()
	if len(v.Ready) != 4 || len(v.FlagOff) != 0 {
		t.Fatalf("after setting flags: ready %d, flag off %d", len(v.Ready), len(v.FlagOff))
	}
	for _, f := range v.Flags.List {
		if f.Name == "WORKFLOWS_ENABLED" && len(f.Issues) != 2 {
			t.Fatalf("issues behind workflows: %v", f.Issues)
		}
	}

	// Users told waits for the user test
	extra := issue("Search", nil)
	if _, err := s.store.DB.Exec(`INSERT INTO issue_ship (issue_id, release_id, updated_at) VALUES (?,?,?)`, extra.ID, rid, store.Now()); err != nil {
		t.Fatal(err)
	}
	alex.do("PUT", "/api/v1/issues/"+extra.Identifier+"/release", map[string]any{"tested": true}, 200, nil)
	if c := alex.status("PUT", "/api/v1/issues/"+extra.Identifier+"/release", map[string]any{"told": true}); c != 409 {
		t.Fatalf("told before the user test: %d", c)
	}

	// day 6 of 7: Marie is reminded once
	testNow = func() time.Time { return time.Now().Add(5*24*time.Hour + time.Hour) }
	defer func() { testNow = time.Now }()
	v = get()
	if ti := v.Tests[jsonID(extra.ID)]; ti == nil || ti.Day != 6 || !ti.Soon {
		t.Fatalf("test info on day 6: %+v", ti)
	}
	s.remindTesters(context.Background(), &team, time.Now())
	s.remindTesters(context.Background(), &team, time.Now())
	var n int
	_ = s.store.DB.QueryRow(`SELECT COUNT(1) FROM notifications WHERE user_id = ? AND kind = 'to_test' AND issue_id = ?`, marie.user.ID, extra.ID).Scan(&n)
	if n != 1 {
		t.Fatalf("reminders for %s: %d", extra.Identifier, n)
	}

	// Pocket AI reads it all
	var ai map[string]any
	alex.do("GET", "/api/v1/teams/WEB/releases/ai", nil, 200, &ai)
	counts, _ := ai["counts"].(map[string]any)
	if counts["ready_to_announce"].(float64) != 4 || counts["to_test"].(float64) != 1 {
		t.Fatalf("ai counts: %v", counts)
	}
	raw, _ := json.Marshal(ai["to_test"])
	if !strings.Contains(string(raw), extra.Identifier) || !strings.Contains(string(raw), `"day":6`) {
		t.Fatalf("ai to test: %s", raw)
	}
	ai = nil
	alex.do("GET", "/api/v1/teams/WEB/releases/ai?part=flags", nil, 200, &ai)
	raw, _ = json.Marshal(ai["flags"])
	if !strings.Contains(string(raw), `"MEETINGS_ENABLED"`) || !strings.Contains(string(raw), `"production":"off"`) || ai["ready_to_announce"] != nil {
		t.Fatalf("ai flags: %s", raw)
	}
}

func jsonID(id int64) string { b, _ := json.Marshal(id); return string(b) }
