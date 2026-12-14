package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// A release published on GitHub marks the issues of its merged pull requests
// as released, posts to Slack, and Users told waits for Tested + Released.
func TestReleasesFlow(t *testing.T) {
	releaseAsync = false
	defer func() { releaseAsync = true }()

	// GitHub: two releases, the commits between them
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/releases"):
			w.Write([]byte(`[{"tag_name":"v1.1.0","published_at":"2026-12-09T15:40:00Z","html_url":"https://github.com/acme/app/releases/tag/v1.1.0"},
				{"tag_name":"v1.0.9","published_at":"2026-12-04T10:00:00Z"},{"tag_name":"v1.0.8","published_at":"2026-12-01T10:00:00Z"},
				{"tag_name":"v1.1.0-rc1","published_at":"2026-12-08T10:00:00Z","prerelease":true}]`))
		case strings.Contains(r.URL.Path, "/compare/v1.0.9...v1.1.0"):
			w.Write([]byte(`{"total_commits":4,"commits":[
				{"commit":{"message":"Merge pull request #12 from acme/web-1-login\n\nFix the login"}},
				{"commit":{"message":"Merge pull request #13 from acme/some-branch\n\nCard form"}},
				{"commit":{"message":"WEB-4: typo in the footer (#14)"}},
				{"commit":{"message":"release: bump version to 1.1.0"}}]}`))
		case strings.Contains(r.URL.Path, "/compare/v1.0.8...v1.0.9"):
			w.Write([]byte(`{"total_commits":1,"commits":[{"commit":{"message":"Merge pull request #9 from acme/web-6-old\n\nOld thing"}}]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer gh.Close()
	oldGH := githubAPI
	githubAPI = gh.URL
	defer func() { githubAPI = oldGH }()

	var mu sync.Mutex
	var slackGot []map[string]any
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		slackGot = append(slackGot, m)
		w.Write([]byte("ok"))
	}))
	defer hookSrv.Close()
	oldOK := slackHookOK
	slackHookOK = func(u string) bool { return strings.HasPrefix(u, hookSrv.URL) }
	defer func() { slackHookOK = oldOK }()

	s, h := apiServer(t)
	alex := person(t, s, h, "alex@example.com", "Alex", "admin")
	marie := person(t, s, h, "marie@example.com", "Marie", "member")
	arno := person(t, s, h, "arno@example.com", "Arno", "member")
	var team store.Team
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Web", "key": "WEB", "preset": "software"}, 201, &team)
	alex.do("POST", "/api/v1/teams/WEB/members", map[string]any{"user_id": marie.user.ID, "role": "member"}, 200, nil)
	alex.do("POST", "/api/v1/teams/WEB/members", map[string]any{"user_id": arno.user.ID, "role": "member"}, 200, nil)
	var states []store.State
	alex.do("GET", "/api/v1/teams/WEB/states", nil, 200, &states)
	done := int64(0)
	for _, st := range states {
		if st.Type == "completed" && done == 0 {
			done = st.ID
		}
	}
	issue := func(title string, extra map[string]any) store.Issue {
		body := map[string]any{"team_id": team.ID, "title": title}
		for k, v := range extra {
			body[k] = v
		}
		var is store.Issue
		alex.do("POST", "/api/v1/issues", body, 201, &is)
		return is
	}
	login := issue("Fix the login", nil)                                 // WEB-1, PR #12 by branch name
	checkout := issue("Checkout", nil)                                   // WEB-2, its sub-issue's PR #13
	card := issue("Card form", map[string]any{"parent_id": checkout.ID}) // WEB-3
	footer := issue("Footer typo", nil)                                  // WEB-4, named in a squash commit
	waiting := issue("Search page", nil)                                 // WEB-5, done, not in the release
	old := issue("Old thing", nil)                                       // WEB-6, in the previous release
	for _, is := range []store.Issue{login, card, checkout, footer, waiting, old} {
		alex.do("PATCH", "/api/v1/issues/"+is.Identifier, map[string]any{"state_id": done}, 200, nil)
	}
	// PR #13 is attached to the card form (as the pull_request webhook would)
	var git struct {
		URL string `json:"url"`
	}
	alex.do("GET", "/api/v1/teams/WEB/git", nil, 200, &git)
	path := git.URL[strings.Index(git.URL, "/hooks/"):]
	hook := func(event, payload string) (int, string) {
		req := httptest.NewRequest("POST", path, strings.NewReader(payload))
		req.Header.Set("X-GitHub-Event", event)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	hook("pull_request", `{"action":"closed","number":13,"repository":{"full_name":"acme/app"},"pull_request":{"title":"WEB-3 card form","html_url":"https://github.com/acme/app/pull/13","merged":true,"state":"closed","head":{"ref":"some-branch"}}}`)

	// off: a release is ignored
	pub := `{"action":"published","release":{"tag_name":"v1.1.0","published_at":"2026-12-09T15:40:00Z","html_url":"https://github.com/acme/app/releases/tag/v1.1.0"},"repository":{"full_name":"acme/app"}}`
	if code, body := hook("release", pub); code != 200 || !strings.Contains(body, "off") {
		t.Fatalf("release while off: %d %s", code, body)
	}
	// members can't switch it on; admins can, with a Slack channel and Marie as the announcer
	if c := marie.status("PUT", "/api/v1/teams/WEB/releases/settings", map[string]any{"enabled": true}); c != 403 {
		t.Fatalf("member changed release settings: %d", c)
	}
	var chans []slackEntry
	alex.do("POST", "/api/v1/teams/WEB/slack", map[string]any{"kind": "channel", "name": "#prod-releases", "value": hookSrv.URL + "/services/T/B/SECRET"}, 200, &chans)
	alex.do("PUT", "/api/v1/teams/WEB/git-token", map[string]any{"github_token": "ghp_test"}, 200, nil)
	alex.do("PUT", "/api/v1/teams/WEB/releases/settings", map[string]any{"enabled": true, "repo": "https://github.com/acme/app", "slack_channel_id": chans[0].ID, "announcers": []int64{marie.user.ID}}, 200, nil)
	var tm store.Team
	alex.do("GET", "/api/v1/teams/WEB", nil, 200, &tm)
	if !tm.ReleasesOn {
		t.Fatal("team does not say releases_on")
	}
	// since = now, so the issues done above count as done after tracking started
	if _, err := s.store.DB.Exec(`UPDATE team_releases SET since = '2000-01-01'`); err != nil {
		t.Fatal(err)
	}

	// another repository's release does not count
	if _, body := hook("release", strings.ReplaceAll(pub, `"acme/app"`, `"acme/docs"`)); !strings.Contains(body, "don't count") {
		t.Fatalf("other repo: %s", body)
	}
	if code, body := hook("release", pub); code != 202 {
		t.Fatalf("release: %d %s", code, body)
	}
	hook("release", pub) // the same again changes nothing

	var view struct {
		CanTell  bool          `json:"can_tell"`
		Ready    []shipRow     `json:"ready"`
		Waiting  []shipRow     `json:"waiting"`
		Releases []releaseInfo `json:"releases"`
	}
	alex.do("GET", "/api/v1/teams/WEB/releases", nil, 200, &view)
	if view.CanTell || len(view.Releases) != 1 || view.Releases[0].Version != "v1.1.0" {
		t.Fatalf("view: %+v", view)
	}
	idents := func(list []shipRow) string {
		var out []string
		for _, x := range list {
			out = append(out, x.Identifier+":"+x.Version)
		}
		return strings.Join(out, ",")
	}
	// nothing tested yet: all waiting (released ones with their version)
	w := idents(view.Waiting)
	for _, want := range []string{"WEB-1:v1.1.0", "WEB-2:v1.1.0", "WEB-4:v1.1.0", "WEB-5:", "WEB-6:"} {
		if !strings.Contains(w, want) {
			t.Fatalf("waiting %s lacks %s", w, want)
		}
	}
	if strings.Contains(w, "WEB-3") {
		t.Fatalf("sub-issue listed on its own: %s", w)
	}
	if len(view.Releases[0].IssueIDs) != 3 {
		t.Fatalf("release issues: %+v", view.Releases[0])
	}
	// Slack: once, with the three issues and the one done but not live (WEB-6 and WEB-5)
	mu.Lock()
	if len(slackGot) != 1 {
		t.Fatalf("slack posts: %d", len(slackGot))
	}
	text, _ := slackGot[0]["text"].(string)
	mu.Unlock()
	for _, want := range []string{"New release on production – v1.1.0 (9 Dec 2026, 16:40)", "WEB-1", "WEB-2", "WEB-4", "Fix the login"} {
		if !strings.Contains(text, want) {
			t.Fatalf("slack text lacks %q: %s", want, text)
		}
	}
	raw, _ := json.Marshal(slackGot[0]["blocks"])
	if !strings.Contains(string(raw), "2 issues are done but not live yet") || !strings.Contains(string(raw), "https://projects.example/team/WEB/releases") {
		t.Fatalf("slack blocks: %s", raw)
	}

	// requested by: a client added on the fly
	var client teamClient
	arno.do("POST", "/api/v1/teams/WEB/clients", map[string]any{"name": " VS&Co "}, 200, &client)
	var out struct {
		Ship    shipRow `json:"ship"`
		CanTell bool    `json:"can_tell"`
	}
	arno.do("PUT", "/api/v1/issues/WEB-1/release", map[string]any{"client_id": client.ID, "requested_user": "PD-Sampling"}, 200, &out)
	if out.Ship.Requested != "client" || out.Ship.ClientName != "VS&Co" || out.Ship.RequestedUser != "PD-Sampling" {
		t.Fatalf("requested: %+v", out.Ship)
	}
	arno.do("PUT", "/api/v1/issues/WEB-4/release", map[string]any{"requested": "internal"}, 200, nil)

	// told before tested: refused; not an announcer: refused
	if c := marie.status("PUT", "/api/v1/issues/WEB-1/release", map[string]any{"told": true}); c != 409 {
		t.Fatalf("told before tested: %d", c)
	}
	arno.do("PUT", "/api/v1/issues/WEB-1/release", map[string]any{"tested": true}, 200, &out)
	if out.Ship.TestedBy == nil || *out.Ship.TestedBy != arno.user.ID {
		t.Fatalf("tested: %+v", out.Ship)
	}
	if c := arno.status("PUT", "/api/v1/issues/WEB-1/release", map[string]any{"told": true}); c != 403 {
		t.Fatalf("non-announcer told: %d", c)
	}
	// a sub-issue tested → its issue is tested
	arno.do("PUT", "/api/v1/issues/WEB-3/release", map[string]any{"tested": true}, 200, nil)
	arno.do("GET", "/api/v1/issues/WEB-2/release", nil, 200, &out)
	if out.Ship.TestedFrom != "sub-issues" || out.Ship.ReleasedFrom != "" || out.Ship.Version != "v1.1.0" {
		t.Fatalf("roll-up: %+v", out.Ship)
	}
	alex.do("GET", "/api/v1/teams/WEB/releases", nil, 200, &view)
	if got := idents(view.Ready); got != "WEB-1:v1.1.0,WEB-2:v1.1.0" && got != "WEB-2:v1.1.0,WEB-1:v1.1.0" {
		t.Fatalf("ready: %s", got)
	}
	marie.do("PUT", "/api/v1/issues/WEB-1/release", map[string]any{"told": true}, 200, &out)
	if out.Ship.ToldAt == nil {
		t.Fatalf("told: %+v", out.Ship)
	}
	// untested can't be unticked once told
	if c := arno.status("PUT", "/api/v1/issues/WEB-1/release", map[string]any{"tested": false}); c != 409 {
		t.Fatalf("untested after told: %d", c)
	}
	// the whole release: WEB-2 told, WEB-4 untested stays
	var all struct{ Told, Untested int }
	marie.do("POST", "/api/v1/teams/WEB/releases/"+strconv.FormatInt(view.Releases[0].ID, 10)+"/told", nil, 200, &all)
	if all.Told != 1 || all.Untested != 1 {
		t.Fatalf("release told: %+v", all)
	}
	alex.do("GET", "/api/v1/teams/WEB/releases", nil, 200, &view)
	if len(view.Ready) != 0 || view.Releases[0].Told != 2 {
		t.Fatalf("after told: ready %s, release %+v", idents(view.Ready), view.Releases[0])
	}

	// history: the release, tested and told show on the issue
	hist, _ := s.store.IssueHistory(t.Context(), login.ID)
	fields := map[string]bool{}
	for _, x := range hist {
		fields[x.Field] = true
	}
	for _, f := range []string{"released", "tested", "users_told", "requested_by"} {
		if !fields[f] {
			t.Fatalf("history lacks %s: %+v", f, fields)
		}
	}

	// past releases: v1.0.9 (compared with v1.0.8) marks WEB-6, told already
	var imp struct {
		Releases int `json:"releases"`
		Issues   int `json:"issues"`
	}
	alex.do("POST", "/api/v1/teams/WEB/releases/import", map[string]any{"count": 5, "mark_told": true}, 200, &imp)
	if imp.Releases != 1 || imp.Issues != 1 {
		t.Fatalf("import: %+v", imp)
	}
	alex.do("GET", "/api/v1/teams/WEB/releases", nil, 200, &view)
	if len(view.Releases) != 2 || strings.Contains(idents(view.Waiting), "WEB-6") {
		t.Fatalf("after import: %d releases, waiting %s", len(view.Releases), idents(view.Waiting))
	}
	mu.Lock()
	if len(slackGot) != 1 {
		t.Fatalf("import posted to Slack")
	}
	mu.Unlock()
}

// Without webhooks (a box GitHub can't reach), "Check now" / the loop finds the
// releases published since tracking started, once each, and posts them to Slack.
func TestReleasesPolled(t *testing.T) {
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/releases"):
			w.Write([]byte(`[{"tag_name":"v2.0.1","published_at":"2026-12-09T15:40:00Z"},{"tag_name":"v2.0.0","published_at":"2026-12-01T10:00:00Z"}]`))
		case strings.Contains(r.URL.Path, "/compare/v2.0.0...v2.0.1"):
			w.Write([]byte(`{"total_commits":1,"commits":[{"commit":{"message":"Merge pull request #3 from acme/web-1-login\n\nLogin"}}]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer gh.Close()
	oldGH := githubAPI
	githubAPI = gh.URL
	defer func() { githubAPI = oldGH }()
	posts := 0
	var mu sync.Mutex
	hookSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		posts++
		mu.Unlock()
		w.Write([]byte("ok"))
	}))
	defer hookSrv.Close()
	oldOK := slackHookOK
	slackHookOK = func(u string) bool { return strings.HasPrefix(u, hookSrv.URL) }
	defer func() { slackHookOK = oldOK }()

	s, h := apiServer(t)
	alex := person(t, s, h, "alex@example.com", "Alex", "admin")
	var team store.Team
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Web", "key": "WEB", "preset": "software"}, 201, &team)
	var is store.Issue
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": team.ID, "title": "Login"}, 201, &is)
	var chans []slackEntry
	alex.do("POST", "/api/v1/teams/WEB/slack", map[string]any{"kind": "channel", "name": "#prod", "value": hookSrv.URL + "/services/T/B/SECRET"}, 200, &chans)
	alex.do("PUT", "/api/v1/teams/WEB/git-token", map[string]any{"github_token": "ghp_test"}, 200, nil)
	alex.do("PUT", "/api/v1/teams/WEB/releases/settings", map[string]any{"enabled": true, "repo": "acme/app", "slack_channel_id": chans[0].ID}, 200, nil)
	if _, err := s.store.DB.Exec(`UPDATE team_releases SET since = '2026-12-05T00:00:00Z'`); err != nil {
		t.Fatal(err)
	}
	var got struct{ Found int }
	alex.do("POST", "/api/v1/teams/WEB/releases/check", nil, 200, &got)
	alex.do("POST", "/api/v1/teams/WEB/releases/check", nil, 200, nil)
	var out struct {
		Ship shipRow `json:"ship"`
	}
	alex.do("GET", "/api/v1/issues/WEB-1/release", nil, 200, &out)
	var n int
	_ = s.store.DB.QueryRow(`SELECT COUNT(1) FROM releases`).Scan(&n)
	mu.Lock()
	defer mu.Unlock()
	if got.Found != 1 || n != 1 || out.Ship.Version != "v2.0.1" || posts != 1 {
		t.Fatalf("polled: found %d, releases %d, version %q, slack posts %d", got.Found, n, out.Ship.Version, posts)
	}
}

// The next release (development since the last release), pull requests without
// an issue (link → live in that release, ignore), and issues that need no release.
func TestReleasesNextAndUnlinked(t *testing.T) {
	releaseAsync = false
	defer func() { releaseAsync = true }()
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/repos/acme/app":
			w.Write([]byte(`{"default_branch":"development"}`))
		case strings.HasSuffix(r.URL.Path, "/releases"):
			w.Write([]byte(`[{"tag_name":"v2.0.1","published_at":"2026-12-09T15:40:00Z"},{"tag_name":"v2.0.0","published_at":"2026-12-01T10:00:00Z"}]`))
		case strings.Contains(r.URL.Path, "/compare/v2.0.0...v2.0.1"):
			w.Write([]byte(`{"total_commits":3,"commits":[
				{"commit":{"message":"Merge pull request #3 from acme/web-1-login\n\nLogin"}},
				{"commit":{"message":"Merge pull request #4 from acme/fix/gr-cc-email\n\nCc the named person"}},
				{"commit":{"message":"Merge pull request #5 from acme/dependabot/npm/x\n\nBump x"}}]}`))
		case strings.Contains(r.URL.Path, "/compare/v2.0.1...development"):
			w.Write([]byte(`{"total_commits":2,"commits":[
				{"commit":{"message":"Merge pull request #6 from acme/feat/search\n\nSearch page (WEB-3)"}},
				{"commit":{"message":"Merge pull request #7 from acme/chore/ci\n\nFaster CI"}}]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer gh.Close()
	oldGH := githubAPI
	githubAPI = gh.URL
	defer func() { githubAPI = oldGH }()
	pendingCache = sync.Map{}

	s, h := apiServer(t)
	alex := person(t, s, h, "alex@example.com", "Alex", "admin")
	var team store.Team
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Web", "key": "WEB", "preset": "software"}, 201, &team)
	done := int64(0)
	for _, st := range team.States {
		if st.Type == "completed" && done == 0 {
			done = st.ID
		}
	}
	for _, title := range []string{"Login", "Cc the named person", "Search page", "SOC 2 review", "Analysis"} {
		var is store.Issue
		alex.do("POST", "/api/v1/issues", map[string]any{"team_id": team.ID, "title": title}, 201, &is)
		alex.do("PATCH", "/api/v1/issues/"+is.Identifier, map[string]any{"state_id": done}, 200, nil)
	}
	var label store.Label
	alex.do("POST", "/api/v1/teams/WEB/labels", map[string]any{"name": "Non-code"}, 201, &label)
	alex.do("PATCH", "/api/v1/issues/WEB-4", map[string]any{"label_ids": []int64{label.ID}}, 200, nil)
	alex.do("PUT", "/api/v1/teams/WEB/git-token", map[string]any{"github_token": "ghp_test"}, 200, nil)
	alex.do("PUT", "/api/v1/teams/WEB/releases/settings", map[string]any{"enabled": true, "repo": "acme/app", "skip_labels": []int64{label.ID}}, 200, nil)
	if _, err := s.store.DB.Exec(`UPDATE team_releases SET since = '2026-12-05T00:00:00Z'`); err != nil {
		t.Fatal(err)
	}
	alex.do("POST", "/api/v1/teams/WEB/releases/check", nil, 200, nil)

	type view struct {
		Next     []shipRow     `json:"next"`
		Waiting  []shipRow     `json:"waiting"`
		Releases []releaseInfo `json:"releases"`
		Pending  struct {
			Base, Branch string
			Unlinked     []relPR `json:"unlinked"`
		} `json:"pending"`
	}
	var v view
	alex.do("GET", "/api/v1/teams/WEB/releases", nil, 200, &v)
	ids := func(list []shipRow) string {
		var o []string
		for _, x := range list {
			o = append(o, x.Identifier)
		}
		sort.Strings(o)
		return strings.Join(o, ",")
	}
	// WEB-3 is on development; WEB-2 (its PR has no ID) and WEB-5 wait; WEB-4 is Non-code
	if ids(v.Next) != "WEB-3" || ids(v.Waiting) != "WEB-1,WEB-2,WEB-5" || v.Pending.Base != "v2.0.1" || v.Pending.Branch != "development" {
		t.Fatalf("next %s, waiting %s, pending %+v", ids(v.Next), ids(v.Waiting), v.Pending)
	}
	if len(v.Pending.Unlinked) != 1 || v.Pending.Unlinked[0].Number != 7 {
		t.Fatalf("pending unlinked: %+v", v.Pending.Unlinked)
	}
	// v2.0.1: #4 has no issue (#5 is a bot)
	if len(v.Releases) != 1 || v.Releases[0].Unlinked != 1 {
		t.Fatalf("release unlinked: %+v", v.Releases)
	}
	var prs struct{ PRs []relPR }
	alex.do("GET", "/api/v1/teams/WEB/releases/"+strconv.FormatInt(v.Releases[0].ID, 10)+"/prs", nil, 200, &prs)
	if len(prs.PRs) != 3 {
		t.Fatalf("release prs: %+v", prs.PRs)
	}
	// link #4 to WEB-2 → live in v2.0.1; ignore #7; WEB-5 needs no release
	var linked struct {
		LiveIn string `json:"live_in"`
	}
	alex.do("POST", "/api/v1/teams/WEB/prs/link", map[string]any{"repo": "acme/app", "number": 4, "issue": "WEB-2"}, 200, &linked)
	if linked.LiveIn != "v2.0.1" {
		t.Fatalf("link: %+v", linked)
	}
	alex.do("POST", "/api/v1/teams/WEB/prs/ignore", map[string]any{"repo": "acme/app", "number": 7, "ignored": true}, 200, nil)
	alex.do("PUT", "/api/v1/issues/WEB-5/release", map[string]any{"no_release": true}, 200, nil)
	alex.do("GET", "/api/v1/teams/WEB/releases", nil, 200, &v)
	if ids(v.Waiting) != "WEB-1,WEB-2" || len(v.Pending.Unlinked) != 0 || v.Releases[0].Unlinked != 0 {
		t.Fatalf("after: waiting %s, pending unlinked %d, release unlinked %d", ids(v.Waiting), len(v.Pending.Unlinked), v.Releases[0].Unlinked)
	}
	for _, x := range v.Waiting {
		if x.Identifier == "WEB-2" && x.Version != "v2.0.1" {
			t.Fatalf("WEB-2 not live after linking: %+v", x)
		}
	}
}

// Work merged after an issue went live, issues not Done yet, and branches
// naming another issue ("web-3-follow-up-on-web-2") all line up with what is
// really on the development branch.
func TestReleasesNextMoreSinceAndInProgress(t *testing.T) {
	releaseAsync = false
	defer func() { releaseAsync = true }()
	third := false
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/repos/acme/app":
			w.Write([]byte(`{"default_branch":"development"}`))
		case strings.HasSuffix(r.URL.Path, "/releases"):
			list := `{"tag_name":"v2.0.1","published_at":"2026-12-09T15:40:00Z"},{"tag_name":"v2.0.0","published_at":"2026-12-01T10:00:00Z"}`
			if third {
				list = `{"tag_name":"v2.0.2","published_at":"2026-12-10T15:40:00Z"},` + list
			}
			w.Write([]byte("[" + list + "]"))
		case strings.Contains(r.URL.Path, "/compare/v2.0.0...v2.0.1"):
			w.Write([]byte(`{"total_commits":2,"commits":[
				{"commit":{"message":"Merge pull request #3 from acme/web-1-login\n\nLogin, part 1"}},
				{"commit":{"message":"Merge pull request #4 from acme/web-2-cc\n\nCc the named person"}}]}`))
		case strings.Contains(r.URL.Path, "/compare/v2.0.1...development"), strings.Contains(r.URL.Path, "/compare/v2.0.1...v2.0.2"):
			w.Write([]byte(`{"total_commits":3,"commits":[
				{"commit":{"message":"Merge pull request #6 from acme/fix/web-1-login-part-2\n\nLogin, part 2 of 2"}},
				{"commit":{"message":"Merge remote-tracking branch 'origin/development' into alex/web-3-search-follow-up-on-web-2"}},
				{"commit":{"message":"Merge pull request #8 from acme/alex/web-3-search-follow-up-on-web-2\n\nSearch page"}}]}`))
		case strings.Contains(r.URL.Path, "/compare/v2.0.2...development"):
			w.Write([]byte(`{"total_commits":0,"commits":[]}`))
		default:
			w.WriteHeader(404)
		}
	}))
	defer gh.Close()
	oldGH := githubAPI
	githubAPI = gh.URL
	defer func() { githubAPI = oldGH }()
	pendingCache = sync.Map{}

	s, h := apiServer(t)
	alex := person(t, s, h, "alex@example.com", "Alex", "admin")
	var team store.Team
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Web", "key": "WEB", "preset": "software"}, 201, &team)
	var done, started int64
	for _, st := range team.States {
		if st.Type == "completed" && done == 0 {
			done = st.ID
		}
		if st.Type == "started" && started == 0 {
			started = st.ID
		}
	}
	for i, title := range []string{"Login", "Cc the named person", "Search page"} {
		var is store.Issue
		alex.do("POST", "/api/v1/issues", map[string]any{"team_id": team.ID, "title": title}, 201, &is)
		state := done
		if i == 2 {
			state = started // WEB-3 is still being worked on
		}
		alex.do("PATCH", "/api/v1/issues/"+is.Identifier, map[string]any{"state_id": state}, 200, nil)
	}
	alex.do("PUT", "/api/v1/teams/WEB/git-token", map[string]any{"github_token": "ghp_test"}, 200, nil)
	alex.do("PUT", "/api/v1/teams/WEB/releases/settings", map[string]any{"enabled": true, "repo": "acme/app"}, 200, nil)
	if _, err := s.store.DB.Exec(`UPDATE team_releases SET since = '2026-12-05T00:00:00Z'`); err != nil {
		t.Fatal(err)
	}
	alex.do("POST", "/api/v1/teams/WEB/releases/check", nil, 200, nil)

	type view struct {
		Next    []shipRow `json:"next"`
		Waiting []shipRow `json:"waiting"`
	}
	find := func(list []shipRow, id string) *shipRow {
		for i := range list {
			if list[i].Identifier == id {
				return &list[i]
			}
		}
		return nil
	}
	var v view
	alex.do("GET", "/api/v1/teams/WEB/releases", nil, 200, &v)
	// WEB-1 is live in v2.0.1 but part 2 is only on development; WEB-3 is
	// merged though not Done; WEB-2 is only named in WEB-3's branch
	if len(v.Next) != 2 {
		t.Fatalf("next: %+v", v.Next)
	}
	if x := find(v.Next, "WEB-1"); x == nil || x.MoreSince != "v2.0.1" || x.Version != "v2.0.1" {
		t.Fatalf("WEB-1: %+v", x)
	}
	if x := find(v.Next, "WEB-3"); x == nil || x.StateType != "started" || x.StateName == "" || x.ReleaseID != nil {
		t.Fatalf("WEB-3: %+v", x)
	}
	if x := find(v.Waiting, "WEB-2"); x == nil || x.Version != "v2.0.1" || x.Next {
		t.Fatalf("WEB-2: %+v", x)
	}
	var box struct{ Ship shipRow }
	alex.do("GET", "/api/v1/issues/WEB-1/release", nil, 200, &box)
	if !box.Ship.Next || box.Ship.MoreSince != "v2.0.1" {
		t.Fatalf("WEB-1 box: %+v", box.Ship)
	}

	// v2.0.2 carries part 2 and the search page
	third = true
	alex.do("POST", "/api/v1/teams/WEB/releases/check", nil, 200, nil)
	alex.do("GET", "/api/v1/teams/WEB/releases", nil, 200, &v)
	if len(v.Next) != 0 {
		t.Fatalf("next after v2.0.2: %+v", v.Next)
	}
	for id, want := range map[string]string{"WEB-1": "v2.0.2", "WEB-2": "v2.0.1", "WEB-3": "v2.0.2"} {
		if x := find(v.Waiting, id); x == nil || x.Version != want {
			t.Fatalf("%s after v2.0.2: %+v (want %s)", id, x, want)
		}
	}
	// an older release read again never moves an issue back
	var relID int64
	if err := s.store.DB.QueryRow(`SELECT id FROM releases WHERE version = 'v2.0.1'`).Scan(&relID); err != nil {
		t.Fatal(err)
	}
	var w1 int64
	_ = s.store.DB.QueryRow(`SELECT id FROM issues WHERE number = 1`).Scan(&w1)
	team2, _ := s.store.GetTeam(context.Background(), team.ID)
	if got := s.markReleased(context.Background(), team2, relID, "v2.0.1", []int64{w1}, true); len(got) != 0 {
		t.Fatalf("moved back: %v", got)
	}
}

// A big release is read to its last commit (not just the first 1000), a
// release recorded before that is read again once, and an issue that moves on
// to a newer release loses its automatic "users told".
func TestReleasesBigAndReadAgain(t *testing.T) {
	releaseAsync = false
	defer func() { releaseAsync = true }()
	page := func(w http.ResponseWriter, r *http.Request, total int, at map[int]string) {
		p, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if p == 0 {
			p = 1
		}
		var commits []string
		for i := (p-1)*100 + 1; i <= min(p*100, total); i++ {
			msg := "chore: commit " + strconv.Itoa(i)
			if m, ok := at[i]; ok {
				msg = m
			}
			b, _ := json.Marshal(msg)
			commits = append(commits, `{"commit":{"message":`+string(b)+`}}`)
		}
		w.Write([]byte(`{"total_commits":` + strconv.Itoa(total) + `,"commits":[` + strings.Join(commits, ",") + `]}`))
	}
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/repos/acme/app":
			w.Write([]byte(`{"default_branch":"development"}`))
		case strings.HasSuffix(r.URL.Path, "/releases"):
			w.Write([]byte(`[{"tag_name":"v2.0.2","published_at":"2026-12-10T15:40:00Z"},{"tag_name":"v2.0.1","published_at":"2026-12-09T15:40:00Z"},{"tag_name":"v2.0.0","published_at":"2026-12-01T10:00:00Z"}]`))
		case strings.Contains(r.URL.Path, "/compare/v2.0.0...v2.0.1"):
			// recorded before as read up to commit 1000: WEB-3 comes later
			page(w, r, 1200, map[int]string{10: "Merge pull request #4 from acme/web-2-search\n\nSearch", 1150: "Merge pull request #6 from acme/web-3-export\n\nExport"})
		case strings.Contains(r.URL.Path, "/compare/v2.0.1...v2.0.2"):
			page(w, r, 2289, map[int]string{5: "Merge pull request #7 from acme/web-2-search-more\n\nSearch, more", 2250: "Merge pull request #9 from acme/web-1-login\n\nLogin"})
		case strings.Contains(r.URL.Path, "/compare/v2.0.2...development"):
			w.Write([]byte(`{"total_commits":0,"commits":[]}`))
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
	var team store.Team
	alex.do("POST", "/api/v1/teams", map[string]any{"name": "Web", "key": "WEB", "preset": "software"}, 201, &team)
	for _, title := range []string{"Login", "Search", "Export"} {
		alex.do("POST", "/api/v1/issues", map[string]any{"team_id": team.ID, "title": title}, 201, nil)
	}
	alex.do("PUT", "/api/v1/teams/WEB/git-token", map[string]any{"github_token": "ghp_test"}, 200, nil)
	alex.do("PUT", "/api/v1/teams/WEB/releases/settings", map[string]any{"enabled": true, "repo": "acme/app"}, 200, nil)
	// v2.0.1 came in through Read past releases (users told) before every
	// commit was read: WEB-2 was found, WEB-3 was missed
	var relID int64
	if err := s.store.DB.QueryRow(`INSERT INTO releases (team_id, repo, version, url, published_at, imported, auto_told, read_all, created_at)
		VALUES (?, 'acme/app', 'v2.0.1', '', '2026-12-09T15:40:00Z', 1, 1, 0, '2026-12-09T15:41:00Z') RETURNING id`, team.ID).Scan(&relID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.DB.Exec(`INSERT INTO issue_ship (issue_id, release_id, told_at, updated_at)
		SELECT id, ?, '2026-12-09T15:40:00Z', '2026-12-09T15:41:00Z' FROM issues WHERE number = 2`, relID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.store.DB.Exec(`UPDATE team_releases SET since = '2026-12-09T16:00:00Z'`); err != nil {
		t.Fatal(err)
	}
	var got struct{ Found int }
	alex.do("POST", "/api/v1/teams/WEB/releases/check", nil, 200, &got)
	type ship struct {
		Ship shipRow `json:"ship"`
	}
	var one, two, three ship
	alex.do("GET", "/api/v1/issues/WEB-1/release", nil, 200, &one)
	alex.do("GET", "/api/v1/issues/WEB-2/release", nil, 200, &two)
	alex.do("GET", "/api/v1/issues/WEB-3/release", nil, 200, &three)
	if got.Found != 1 || one.Ship.Version != "v2.0.2" {
		t.Fatalf("big release: found %d, WEB-1 in %q", got.Found, one.Ship.Version)
	}
	if three.Ship.Version != "v2.0.1" || three.Ship.ToldAt == nil {
		t.Fatalf("read again: WEB-3 in %q, told %v", three.Ship.Version, three.Ship.ToldAt)
	}
	if two.Ship.Version != "v2.0.2" || two.Ship.ToldAt != nil {
		t.Fatalf("moved on: WEB-2 in %q, told %v", two.Ship.Version, two.Ship.ToldAt)
	}
	var prs, unread int
	_ = s.store.DB.QueryRow(`SELECT COUNT(1) FROM release_prs`).Scan(&prs)
	_ = s.store.DB.QueryRow(`SELECT COUNT(1) FROM releases WHERE read_all = 0`).Scan(&unread)
	if prs != 4 || unread != 0 {
		t.Fatalf("pull requests %d, releases still to read %d", prs, unread)
	}
}
