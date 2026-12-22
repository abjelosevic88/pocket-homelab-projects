package server

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

const menuV1 = `
import { Bot } from 'icons';
type Item = { id: string; label: string; path?: string };
const HIDDEN_IDS: ReadonlySet<string> = new Set(['old-dashboard']);
export function sections({ isAdmin, showRoi = false, showData = false }: Flags): Section[] {
  const canSee = (isAdmin && showData) || showRoi;
  const work: Item[] = [
    ...(isAdmin
      ? [{ id: 'questions', label: 'Questions', path: '/questions' as const, internal: true }]
      : []),
    { id: 'todo', label: 'To do', path: '/todo' },
    ...(canSee ? [{ id: 'reports', label: 'Reports', path: '/reports' }] : []),
  ];
  const out: Section[] = [
    ...(work.length ? [{ header: 'Work', items: work }] : []),
    { header: 'Insights', items: [{ id: 'old-dashboard', label: 'Dashboard', path: '/d' }, { id: 'roi', label: 'ROI', path: '/roi' }] },
  ];
  if (isAdmin) {
    // { id: 'commented', label: 'Not a page' }
    out.push({ header: 'Tools', slot: 'internal', items: [{ id: 'logs', label: 'Logs', path: '/logs' }] });
  }
  if (!isAdmin) return out;
  out.push({ header: 'More', items: [{ id: 'users', label: 'Users', path: '/users' }] });
  return out;
}
`

func TestReadMenu(t *testing.T) {
	got := map[string]menuPage{}
	for _, p := range readMenu(menuV1) {
		got[p.ID] = p
	}
	want := map[string]menuPage{
		"questions": {Label: "Questions", Section: "Work", Internal: true, Who: "admins"},
		"todo":      {Label: "To do", Section: "Work", Who: "everyone"},
		"reports":   {Label: "Reports", Section: "Work", Who: "some", Why: []string{"showRoi"}},
		"roi":       {Label: "ROI", Section: "Insights", Who: "everyone"},
		"logs":      {Label: "Logs", Section: "Tools", Internal: true, Who: "admins"},
		"users":     {Label: "Users", Section: "More", Who: "admins"},
	}
	if len(got) != len(want) {
		t.Fatalf("pages: %+v", got)
	}
	for id, w := range want {
		g := got[id]
		if g.Label != w.Label || g.Section != w.Section || g.Internal != w.Internal || g.Who != w.Who || strings.Join(g.Why, ",") != strings.Join(w.Why, ",") {
			t.Errorf("%s: got %+v, want %+v", id, g, w)
		}
	}
	// broken or foreign files never panic
	for _, src := range []string{"", "{", "}", "((([", "a ? b", "const x = `a${", "'", "if (", "if (x", "const", "... x", "{ id: 'a', label: ", "x ? { id: 'a', label: 'A' } : ", "é ? 'ü' : \"—\"", menuV1[:300], menuV1[300:]} {
		readMenu(src)
	}
}

func TestDeclaredPages(t *testing.T) {
	for body, want := range map[string]string{
		"New page: Open items, everyone":              "Open items|everyone",
		"- **New page:** `Open items` (admins only)":  "Open items|admins",
		"New page: Costs – internal":                  "Costs|admins",
		"New page: Follow-up list":                    "Follow-up list|",
		"New page: none":                              "",
		"<!-- New page: NAME, everyone or admins -->": "",
		"New page: NAME, everyone":                    "",
		"This adds a new page for costs":              "",
	} {
		got := ""
		for _, d := range parseDeclaredPages(body) {
			got += d.name + "|" + d.who
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", body, got, want)
		}
	}
}

// The next release's page changes: found in the menu, traced to their pull
// request and issue, OK'd by the approvers only, and asked again when they change.
func TestPageChanges(t *testing.T) {
	releaseAsync = false
	defer func() { releaseAsync = true }()
	menuV2 := strings.Replace(menuV1, `...(isAdmin
      ? [{ id: 'questions', label: 'Questions', path: '/questions' as const, internal: true }]
      : []),`, `{ id: 'open-items', label: 'Open items', path: '/open-items', alsoActive: ['/questions'] },
    ...(isAdmin ? [{ id: 'keys', label: 'Keys', path: '/keys' }] : []),`, 1)
	menuV2 = strings.Replace(menuV2, "label: 'ROI'", "label: 'Return'", 1)
	menuV3 := strings.Replace(menuV2, "label: 'Open items'", "label: 'My items'", 1)
	dev := menuV2
	latest := "v1.0.0"
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		file := func(text string) {
			w.Write([]byte(`{"type":"file","encoding":"base64","content":"` + base64.StdEncoding.EncodeToString([]byte(text)) + `"}`))
		}
		switch {
		case r.URL.Path == "/graphql":
			w.Write([]byte(`{"data":{"repository":{"p31":{"number":31,"body":"New page: Open items, admins"},"p32":{"number":32,"body":"New page: Welcome tour, everyone"}}}}`))
		case strings.HasSuffix(r.URL.Path, "/contents/src/nav.ts"):
			switch q.Get("ref") {
			case "development", "c2":
				file(dev)
			case "v1.0.0", "c1":
				file(menuV1)
			case "v1.1.0":
				file(menuV2)
			default:
				w.WriteHeader(404)
			}
		case strings.HasSuffix(r.URL.Path, "/commits"):
			if q.Get("path") != "src/nav.ts" {
				w.WriteHeader(400)
			} else if q.Get("sha") == "development" {
				w.Write([]byte(`[{"sha":"m1","parents":[{"sha":"c1"},{"sha":"c2"}]},{"sha":"c2","parents":[{"sha":"c1"}]},{"sha":"c1","parents":[{"sha":"c0"}]}]`))
			} else {
				w.Write([]byte(`[{"sha":"c1","parents":[{"sha":"c0"}]}]`))
			}
		case strings.HasSuffix(r.URL.Path, "/commits/c2/pulls"):
			w.Write([]byte(`[{"number":31,"title":"One page for all","html_url":"https://github.com/acme/app/pull/31","merged_at":"2026-12-20T10:00:00Z","head":{"ref":"web-1-one-page"},"base":{"ref":"development"}}]`))
		case strings.Contains(r.URL.Path, "/compare/"):
			w.Write([]byte(`{"total_commits":2,"commits":[{"commit":{"message":"Merge pull request #31 from acme/web-1-one-page\n\nOne page for all"}},{"commit":{"message":"Tour (#32)"}}]}`))
		case strings.HasSuffix(r.URL.Path, "/releases/latest"):
			w.Write([]byte(`{"tag_name":"` + latest + `","published_at":"2026-12-01T10:00:00Z"}`))
		case strings.HasSuffix(r.URL.Path, "/releases"):
			w.Write([]byte(`[]`))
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
	pendingCache.Delete(team.ID)
	pagesCache.Delete(team.ID)
	for _, p := range []int64{marie.user.ID, arno.user.ID} {
		alex.do("POST", "/api/v1/teams/WEB/members", map[string]any{"user_id": p, "role": "member"}, 200, nil)
	}
	var is store.Issue
	alex.do("POST", "/api/v1/issues", map[string]any{"team_id": team.ID, "title": "Open items"}, 201, &is)
	alex.do("PUT", "/api/v1/teams/WEB/git-token", map[string]any{"github_token": "ghp_test"}, 200, nil)
	const settings = "/api/v1/teams/WEB/releases/settings"
	alex.do("PUT", settings, map[string]any{"enabled": true, "repo": "acme/app", "branch": "development"}, 200, nil)

	type view struct {
		Pages *pageChanges `json:"pages"`
	}
	look := func(p *apiClient) *pageChanges {
		t.Helper()
		var v view
		p.do("GET", "/api/v1/teams/WEB/releases", nil, 200, &v)
		return v.Pages
	}
	if look(alex) != nil {
		t.Fatal("page changes without a menu file")
	}
	if c := alex.status("PUT", settings, map[string]any{"page_file": "../../etc/passwd"}); c != 400 {
		t.Fatalf("bad menu file: %d", c)
	}
	if c := alex.status("PUT", settings, map[string]any{"page_approvers": []int64{9999}}); c != 400 {
		t.Fatalf("stranger as approver: %d", c)
	}
	alex.do("PUT", settings, map[string]any{"page_file": "src/missing.ts"}, 200, nil)
	if p := look(alex); p == nil || !strings.Contains(p.Error, "not in the repository") {
		t.Fatalf("missing file: %+v", p)
	}
	alex.do("PUT", settings, map[string]any{"page_file": "src/nav.ts", "page_approvers": []int64{marie.user.ID}}, 200, nil)
	// other settings leave them alone
	alex.do("PUT", settings, map[string]any{"test_days": 5}, 200, nil)

	p := look(marie)
	if p == nil || p.Error != "" || !p.CanOK {
		t.Fatalf("pages: %+v", p)
	}
	by := map[string]pageChange{}
	for _, c := range p.Changes {
		by[c.Label] = c
	}
	if len(p.Changes) != 4 || p.Waiting != 4 {
		t.Fatalf("changes: %+v", p.Changes)
	}
	open := by["Open items"]
	if open.Kinds[0] != "added" || open.Now.Who != "everyone" || strings.Join(open.Replaces, ",") != "Questions" || open.Declared != "admins" || len(open.Warnings) != 1 {
		t.Fatalf("open items: %+v", open)
	}
	if len(open.PRs) != 1 || open.PRs[0].Number != 31 || len(open.PRs[0].Issues) != 1 || open.PRs[0].Issues[0].Identifier != "WEB-1" {
		t.Fatalf("open items' pull request: %+v", open.PRs)
	}
	if k := by["Keys"]; len(k.Warnings) != 1 || !strings.Contains(k.Warnings[0], "isn’t marked Internal") {
		t.Fatalf("keys: %+v", k)
	}
	if k := by["Return"]; k.Kinds[0] != "renamed" || k.Was.Label != "ROI" {
		t.Fatalf("renamed: %+v", k)
	}
	if k := by["Welcome tour"]; k.Kinds[0] != "declared" || k.Now != nil || k.PRs[0].Number != 32 {
		t.Fatalf("declared only: %+v", k)
	}

	// only an approver gives the OK, once
	ok := func(print string, on bool) map[string]any { return map[string]any{"print": print, "ok": on} }
	const okURL = "/api/v1/teams/WEB/releases/pages/ok"
	for _, x := range []*apiClient{arno, alex} {
		if c := x.status("POST", okURL, ok(open.Print, true)); c != 403 {
			t.Fatalf("not an approver: %d", c)
		}
	}
	if look(arno).CanOK {
		t.Fatal("arno may give the OK")
	}
	marie.do("POST", okURL, ok(open.Print, true), 200, nil)
	if c := marie.status("POST", okURL, ok("nonsense", true)); c != 409 {
		t.Fatalf("unknown change: %d", c)
	}
	find := func(p *pageChanges, label string) pageChange {
		for _, c := range p.Changes {
			if c.Label == label {
				return c
			}
		}
		t.Fatalf("no %s in %+v", label, p.Changes)
		return pageChange{}
	}
	p = look(alex)
	if c := find(p, "Open items"); p.Waiting != 3 || c.OKBy == nil || *c.OKBy != marie.user.ID || c.OKAt == "" {
		t.Fatalf("after the OK: %+v", p)
	}
	marie.do("POST", okURL, ok(open.Print, false), 200, nil)
	if look(alex).Waiting != 4 {
		t.Fatal("the OK was not taken back")
	}
	marie.do("POST", okURL, ok(open.Print, true), 200, nil)

	// the page changes again before the release: it needs a new OK
	dev = menuV3
	alex.do("POST", "/api/v1/teams/WEB/releases/check", map[string]any{}, 200, nil)
	p = look(alex)
	if c := find(p, "My items"); c.OKAt != "" || p.Waiting != len(p.Changes) {
		t.Fatalf("an old OK counts for a new change: %+v", p)
	}
	// and back: the closed OK doesn't come back by itself
	dev = menuV2
	alex.do("POST", "/api/v1/teams/WEB/releases/check", map[string]any{}, 200, nil)
	if c := find(look(alex), "Open items"); c.OKAt != "" {
		t.Fatalf("a closed OK came back: %+v", c)
	}
	// live: nothing left of the menu's changes
	latest = "v1.1.0"
	alex.do("POST", "/api/v1/teams/WEB/releases/check", map[string]any{}, 200, nil)
	for _, c := range look(alex).Changes {
		if c.Now != nil {
			t.Fatalf("still listed after the release: %+v", c)
		}
	}
	alex.do("PUT", settings, map[string]any{"page_file": ""}, 200, nil)
	if look(alex) != nil {
		t.Fatal("still tracked")
	}
}
