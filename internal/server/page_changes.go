package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// Page changes: which pages the next release adds to the app, renames, moves,
// opens to other people or removes. The team names the file its menu is
// written in (Team settings → Releases → Page changes); that file is read at
// the last release and on the development branch, and what differs is listed
// with who sees the page, the pull requests and issues behind it, and a
// warning when it looks wrong (only admins see it, but it isn't marked
// Internal). The team's page approvers tick "Page OK"; until then Releases
// warns before the push. Nothing is blocked on GitHub.
//
// A pull request can say it itself, for what the menu can't tell:
// "New page: Open items, everyone" (or admins) in its description.

func init() {
	extraRoutes = append(extraRoutes, func(s *Server, r chi.Router) {
		r.Post("/teams/{ref}/releases/pages/ok", s.handlePageOK)
	})
}

type pagePR struct {
	Number int     `json:"number"`
	Title  string  `json:"title"`
	URL    string  `json:"url"`
	Issues []pageI `json:"issues"`

	branch string
}

type pageI struct {
	Identifier string `json:"identifier"`
	Title      string `json:"title"`
}

// pageChange is one page of the next release that differs from production.
type pageChange struct {
	Print    string    `json:"print"` // identifies exactly this change
	Label    string    `json:"label"`
	Kinds    []string  `json:"kinds"` // added | removed | renamed | moved | audience | opened | declared
	Now      *menuPage `json:"now"`   // nil = removed
	Was      *menuPage `json:"was"`   // nil = added
	Replaces []string  `json:"replaces"`
	Declared string    `json:"declared"` // who sees it, as the pull request says: everyone | admins | ""
	Warnings []string  `json:"warnings"`
	PRs      []pagePR  `json:"prs"`
	OKBy     *int64    `json:"ok_by"`
	OKAt     string    `json:"ok_at"`
}

type pageChanges struct {
	File    string       `json:"file"`
	Base    string       `json:"base"`
	Branch  string       `json:"branch"`
	At      string       `json:"at"`
	Error   string       `json:"error"`
	Changes []pageChange `json:"changes"`
	Waiting int          `json:"waiting"` // changes without an OK
	CanOK   bool         `json:"can_ok"`
	repo    string
}

// pagesCache keeps each team's page changes between reads (team id → *pageChanges).
var pagesCache sync.Map

// pageReads: one read per team at a time.
var pageReads sync.Map

func pageReadLock(teamID int64) *sync.Mutex {
	v, _ := pageReads.LoadOrStore(teamID, &sync.Mutex{})
	return v.(*sync.Mutex)
}

// canOKPages: the team's page approvers, or its admins when it has none.
func canOKPages(st releaseSettings, a *access, teamID int64) bool {
	if len(st.PageApprovers) == 0 {
		return a.teams[teamID] == "admin"
	}
	for _, id := range st.PageApprovers {
		if id == a.uid {
			return true
		}
	}
	return false
}

func cleanPageFile(v string) (string, error) {
	f := strings.Trim(strings.TrimSpace(v), "/")
	if f != "" && (!flagFileRe.MatchString(f) || strings.Contains(f, "..")) {
		return "", badRequest("write the menu's file as its path in the repository, e.g. apps/web/src/nav-config.ts")
	}
	return f, nil
}

// pagesOf answers the next release's page changes (nil = the team doesn't
// track pages, or there is no next release to look at), reading them again
// when older than maxAge.
func (s *Server) pagesOf(ctx context.Context, team *store.Team, p *pendingRelease, maxAge time.Duration) *pageChanges {
	st := s.releaseSettingsOf(ctx, team.ID)
	if st.PageFile == "" || p == nil || p.Base == "" || p.Branch == "" || p.Error != "" {
		return nil
	}
	cached := func() *pageChanges {
		v, ok := pagesCache.Load(team.ID)
		if !ok {
			return nil
		}
		c := v.(*pageChanges)
		at, err := time.Parse(time.RFC3339Nano, c.At)
		keep := maxAge
		if c.Error != "" { // a failed read is tried again soon
			keep = min(keep, 2*time.Minute)
		}
		if err != nil || time.Since(at) >= keep || c.File != st.PageFile || c.Base != p.Base || c.Branch != p.Branch || c.repo != p.Repo {
			return nil
		}
		return c
	}
	c := cached()
	if c == nil {
		mu := pageReadLock(team.ID)
		mu.Lock()
		if c = cached(); c == nil {
			c = s.readPages(ctx, team, st, p)
			pagesCache.Store(team.ID, c)
		}
		mu.Unlock()
	}
	return s.withPageOKs(ctx, team, c)
}

// withPageOKs copies the changes with their issues and OKs as they are now.
func (s *Server) withPageOKs(ctx context.Context, team *store.Team, c *pageChanges) *pageChanges {
	out := *c
	out.Changes = append([]pageChange{}, c.Changes...)
	type okd struct {
		by *int64
		at string
	}
	oks := map[string]okd{}
	if rows, err := s.store.DB.QueryContext(ctx, `SELECT print, ok_by, ok_at FROM page_oks WHERE team_id = ? AND repo = ? AND closed_at IS NULL`, team.ID, c.repo); err == nil {
		for rows.Next() {
			var print string
			var o okd
			if rows.Scan(&print, &o.by, &o.at) == nil {
				oks[print] = o
			}
		}
		rows.Close()
	}
	// the pull requests' issues, as they are linked now
	var prs []relPR
	at := map[int]int{}
	for _, ch := range out.Changes {
		for _, pr := range ch.PRs {
			if _, ok := at[pr.Number]; !ok {
				at[pr.Number] = len(prs)
				prs = append(prs, relPR{Number: pr.Number, Title: pr.Title, Branch: pr.branch, URL: pr.URL, IssueIDs: []int64{}})
			}
		}
	}
	issues := map[int64]pageI{}
	for _, id := range s.matchMerges(ctx, team, prs, nil) {
		var i pageI
		if s.store.DB.QueryRowContext(ctx, `SELECT `+store.IdentSQL("i", "t")+`, i.title FROM issues i JOIN teams t ON t.id = i.team_id WHERE i.id = ? AND i.team_id = ? AND i.deleted_at IS NULL`, id, team.ID).Scan(&i.Identifier, &i.Title) == nil {
			issues[id] = i
		}
	}
	out.Waiting = 0
	for i := range out.Changes {
		ch := &out.Changes[i]
		ch.PRs = append([]pagePR{}, ch.PRs...)
		for j := range ch.PRs {
			ch.PRs[j].Issues = []pageI{}
			for _, id := range prs[at[ch.PRs[j].Number]].IssueIDs {
				if is, ok := issues[id]; ok {
					ch.PRs[j].Issues = append(ch.PRs[j].Issues, is)
				}
			}
		}
		if o, ok := oks[ch.Print]; ok {
			ch.OKBy, ch.OKAt = o.by, o.at
		} else {
			out.Waiting++
		}
	}
	return &out
}

// readPages compares the menu at the last release with the development branch's.
func (s *Server) readPages(ctx context.Context, team *store.Team, st releaseSettings, p *pendingRelease) *pageChanges {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out := &pageChanges{File: st.PageFile, Base: p.Base, Branch: p.Branch, At: store.Now(), Changes: []pageChange{}, repo: p.Repo}
	tok := s.store.TeamGitHubToken(ctx, team.ID)
	fail := func(msg string) *pageChanges { out.Error = msg; return out }

	nowSrc, err := githubFile(ctx, tok, p.Repo, st.PageFile, p.Branch)
	if err != nil {
		return fail(err.Error())
	}
	if nowSrc == "" {
		return fail(st.PageFile + " is not in the repository on " + p.Branch + ": check the menu file in Team settings → Releases")
	}
	now := readMenu(nowSrc)
	if len(now) == 0 {
		return fail("no pages found in " + st.PageFile + ": its menu rows need an id (or a path) and a label written out in the file")
	}
	wasSrc, err := githubFile(ctx, tok, p.Repo, st.PageFile, p.Base)
	if err != nil {
		return fail(err.Error())
	}
	was := readMenu(wasSrc)
	if len(was) == 0 {
		return fail(p.Base + " has no menu in " + st.PageFile + " to compare with: page changes show from the release after it")
	}
	out.Changes = diffMenus(was, now)

	if err := s.pageSources(ctx, tok, p, st.PageFile, out.Changes); err != nil {
		s.log.Warn("page changes: pull requests", "team", team.Key, "err", err) // the changes stand without them
	}
	bodies, err := githubPRBodies(ctx, tok, p.Repo, p.prs)
	if err != nil {
		s.log.Warn("page changes: descriptions", "team", team.Key, "err", err)
	}
	out.Changes = applyDeclared(out.Changes, p.prs, bodies)
	for i := range out.Changes {
		ch := &out.Changes[i]
		ch.Warnings = pageWarnings(ch)
		ch.Print = pagePrint(ch)
	}
	if err == nil { // a full read: OKs of changes that are no longer there are done with
		prints := []string{}
		for _, ch := range out.Changes {
			prints = append(prints, ch.Print)
		}
		list, _ := json.Marshal(prints)
		_, _ = s.store.DB.ExecContext(ctx, `UPDATE page_oks SET closed_at = ? WHERE team_id = ? AND repo = ? AND closed_at IS NULL AND print NOT IN (SELECT value FROM json_each(?))`,
			store.Now(), team.ID, p.Repo, string(list))
	}
	return out
}

func sameWho(a, b menuPage) bool {
	return a.Who == b.Who && a.Internal == b.Internal && (a.Who != "some" || strings.Join(a.Why, " ") == strings.Join(b.Why, " "))
}

// diffMenus lists what differs, new pages first. A page that took over the
// address of a removed one says what it replaces (one change, not three).
func diffMenus(was, now []menuPage) []pageChange {
	old := map[string]menuPage{}
	for _, p := range was {
		old[p.ID] = p
	}
	kept := map[string]bool{}
	var added, changed, removed []pageChange
	for _, p := range now {
		p := p
		kept[p.ID] = true
		o, ok := old[p.ID]
		if !ok {
			added = append(added, pageChange{Label: p.Label, Kinds: []string{"added"}, Now: &p})
			continue
		}
		kinds := []string{}
		if o.Soon && !p.Soon {
			kinds = append(kinds, "opened")
		}
		if o.Label != p.Label {
			kinds = append(kinds, "renamed")
		}
		if o.Section != p.Section {
			kinds = append(kinds, "moved")
		}
		if !sameWho(o, p) {
			kinds = append(kinds, "audience")
		}
		if len(kinds) > 0 {
			changed = append(changed, pageChange{Label: p.Label, Kinds: kinds, Now: &p, Was: &o})
		}
	}
	for _, o := range was {
		o := o
		if kept[o.ID] {
			continue
		}
		taken := false
		for i := range added {
			for _, s := range added[i].Now.strs {
				if o.Path != "" && s == o.Path {
					added[i].Replaces = append(added[i].Replaces, o.Label)
					taken = true
					break
				}
			}
			if taken {
				break
			}
		}
		if !taken {
			removed = append(removed, pageChange{Label: o.Label, Kinds: []string{"removed"}, Was: &o})
		}
	}
	out := append(append(added, changed...), removed...)
	for i := range out {
		if out[i].Replaces == nil {
			out[i].Replaces = []string{}
		}
		out[i].Warnings, out[i].PRs = []string{}, []pagePR{}
	}
	if out == nil {
		out = []pageChange{}
	}
	return out
}

func pageWarnings(ch *pageChange) []string {
	out := []string{}
	p := ch.Now
	if p == nil {
		return out
	}
	if p.Who == "admins" && !p.Internal {
		out = append(out, "Only admins see it, but it isn’t marked Internal.")
	}
	if p.Who != "admins" && p.Who != "" && p.Internal {
		out = append(out, "It is marked Internal, but not only admins can see it.")
	}
	switch {
	case ch.Declared == "admins" && p.Who == "everyone":
		out = append(out, "Its pull request says admins only, but the menu shows it to everyone.")
	case ch.Declared == "admins" && p.Who == "some":
		out = append(out, "Its pull request says admins only, but the menu can show it to other users.")
	case ch.Declared == "everyone" && p.Who == "admins":
		out = append(out, "Its pull request says everyone, but the menu shows it only to admins.")
	}
	return out
}

// pagePrint identifies exactly this change: another name, place or audience is another change.
func pagePrint(ch *pageChange) string {
	side := func(p *menuPage) string {
		if p == nil {
			return "-"
		}
		why := ""
		if p.Who == "some" {
			why = strings.Join(p.Why, " ")
		}
		return fmt.Sprintf("%q %q %q %v %v %s %q", p.ID, p.Label, p.Section, p.Internal, p.Soon, p.Who, why)
	}
	said := ""
	if ch.Now == nil && ch.Was == nil { // only its pull request says it; otherwise the menu counts
		said = strings.ToLower(ch.Label) + " " + ch.Declared
	}
	h := sha256.Sum256([]byte(strings.Join(ch.Kinds, ",") + "\n" + side(ch.Was) + "\n" + side(ch.Now) + "\n" + said))
	return hex.EncodeToString(h[:12])
}

// ---------- which pull request did it ----------

// pageCommits: what a commit changed in the menu never changes (repo@sha path → its page ids and pull request).
var pageCommits sync.Map

type pageCommit struct {
	ids map[string]bool // the pages it touched
	pr  *pagePR
}

type ghCommitRef struct {
	SHA     string `json:"sha"`
	Parents []struct {
		SHA string `json:"sha"`
	} `json:"parents"`
}

// pageSources finds, for each change, the pull requests whose commits to the
// menu file since the last release touched that page.
func (s *Server) pageSources(ctx context.Context, tok string, p *pendingRelease, file string, changes []pageChange) error {
	if len(changes) == 0 {
		return nil
	}
	list := func(ref string) ([]ghCommitRef, error) {
		var out []ghCommitRef
		err := githubGet(ctx, tok, "/repos/"+p.Repo+"/commits?per_page=100&sha="+url.QueryEscape(ref)+"&path="+url.QueryEscape(file), &out)
		return out, err
	}
	head, err := list(p.Branch)
	if err != nil {
		return fmt.Errorf("reading the menu's commits: %w", err)
	}
	base, err := list(p.Base)
	if err != nil {
		return fmt.Errorf("reading the menu's commits: %w", err)
	}
	live := map[string]bool{}
	for _, c := range base {
		live[c.SHA] = true
	}
	read := 0
	for _, c := range head { // newest first
		if live[c.SHA] || len(c.Parents) != 1 {
			continue
		}
		if read++; read > 40 {
			break
		}
		pc, err := s.pageCommitOf(ctx, tok, p, file, c.SHA, c.Parents[0].SHA)
		if err != nil {
			return err
		}
		if pc.pr == nil {
			continue
		}
		for i := range changes {
			ch := &changes[i]
			id := ""
			if ch.Now != nil {
				id = ch.Now.ID
			} else if ch.Was != nil {
				id = ch.Was.ID
			}
			if !pc.ids[id] || len(ch.PRs) >= 4 {
				continue
			}
			known := false
			for _, x := range ch.PRs {
				known = known || x.Number == pc.pr.Number
			}
			if !known {
				ch.PRs = append(ch.PRs, *pc.pr)
			}
		}
	}
	return nil
}

func (s *Server) pageCommitOf(ctx context.Context, tok string, p *pendingRelease, file, sha, parent string) (*pageCommit, error) {
	key := strings.ToLower(p.Repo) + "@" + sha + " " + file
	if v, ok := pageCommits.Load(key); ok {
		return v.(*pageCommit), nil
	}
	after, err := githubFile(ctx, tok, p.Repo, file, sha)
	if err != nil {
		return nil, err
	}
	before, err := githubFile(ctx, tok, p.Repo, file, parent)
	if err != nil {
		return nil, err
	}
	pc := &pageCommit{ids: map[string]bool{}}
	for _, ch := range diffMenus(readMenu(before), readMenu(after)) {
		if ch.Now != nil {
			pc.ids[ch.Now.ID] = true
		} else {
			pc.ids[ch.Was.ID] = true
		}
	}
	if len(pc.ids) > 0 {
		var prs []struct {
			Number   int     `json:"number"`
			Title    string  `json:"title"`
			HTMLURL  string  `json:"html_url"`
			MergedAt *string `json:"merged_at"`
			Head     struct {
				Ref string `json:"ref"`
			} `json:"head"`
			Base struct {
				Ref string `json:"ref"`
			} `json:"base"`
		}
		if err := githubGet(ctx, tok, "/repos/"+p.Repo+"/commits/"+sha+"/pulls", &prs); err != nil {
			return nil, err
		}
		for _, x := range prs { // the one that merged it into the development branch
			if x.MergedAt != nil && (pc.pr == nil || x.Base.Ref == p.Branch) {
				pc.pr = &pagePR{Number: x.Number, Title: x.Title, URL: x.HTMLURL, branch: x.Head.Ref}
				if x.Base.Ref == p.Branch {
					break
				}
			}
		}
	}
	if len(pc.ids) == 0 || pc.pr != nil { // without its pull request, asked again next time
		pageCommits.Store(key, pc)
	}
	return pc, nil
}

// ---------- what a pull request says itself ----------

var (
	declaredPageRe = regexp.MustCompile(`(?im)^[ \t>*_#-]*new[ _-]?pages?[ \t*_]*:[ \t*_]*(.*)$`)
	htmlCommentRe  = regexp.MustCompile(`(?s)<!--.*?-->`)
	pageWhoRe      = regexp.MustCompile(`(?i)^(.*?)[ \t]*(?:,|\(|[–—:]|[ \t]-)[ \t]*(?:for |visible to |shown to )?(?:all |only )?(everyone|everybody|all|users|clients|admins?|admins?[ -]only|internal|internal only)[ \t.)]*$`)
)

type declaredPage struct {
	name, who string
	pr        relPR
}

// parseDeclaredPages reads "New page: NAME, everyone|admins" lines of a
// pull request's description ("none" and the template's own words say nothing).
func parseDeclaredPages(body string) []declaredPage {
	var out []declaredPage
	for _, m := range declaredPageRe.FindAllStringSubmatch(htmlCommentRe.ReplaceAllString(body, ""), 5) {
		v := strings.TrimSpace(strings.NewReplacer("`", "", "*", "", "<", "", ">", "", "[", "", "]", "", "\r", "").Replace(m[1]))
		d := declaredPage{name: v}
		if w := pageWhoRe.FindStringSubmatch(v); w != nil {
			d.name = strings.TrimSpace(w[1])
			if l := strings.ToLower(w[2]); strings.HasPrefix(l, "admin") || strings.HasPrefix(l, "internal") {
				d.who = "admins"
			} else {
				d.who = "everyone"
			}
		}
		d.name = strings.Trim(d.name, " .\"'“”")
		switch low := strings.ToLower(d.name); {
		case low == "", low == "none", low == "no", low == "n/a", low == "na", low == "-", low == "name", low == "page name", strings.HasPrefix(low, "none "), strings.HasPrefix(low, "none,"):
			continue
		}
		if len([]rune(d.name)) > 80 {
			d.name = string([]rune(d.name)[:80])
		}
		out = append(out, d)
	}
	return out
}

// applyDeclared puts what the pull requests say onto the pages found in the
// menu; one the menu doesn't have is listed on its own.
func applyDeclared(changes []pageChange, prs []relPR, bodies map[int]string) []pageChange {
	for _, pr := range prs {
		for _, d := range parseDeclaredPages(bodies[pr.Number]) {
			src := pagePR{Number: pr.Number, Title: pr.Title, URL: pr.URL, branch: pr.Branch}
			found := -1
			for i := range changes {
				if strings.EqualFold(changes[i].Label, d.name) {
					found = i
				}
			}
			if found < 0 {
				changes = append(changes, pageChange{Label: d.name, Kinds: []string{"declared"}, Replaces: []string{}, PRs: []pagePR{}, Warnings: []string{}})
				found = len(changes) - 1
			}
			ch := &changes[found]
			if d.who != "" && ch.Declared == "" { // the newest pull request comes first
				ch.Declared = d.who
			}
			known := false
			for _, x := range ch.PRs {
				known = known || x.Number == pr.Number
			}
			if !known {
				ch.PRs = append(ch.PRs, src)
			}
		}
	}
	return changes
}

// githubPRBodies reads the pull requests' descriptions, 50 in one question.
func githubPRBodies(ctx context.Context, tok, repo string, prs []relPR) (map[int]string, error) {
	out := map[int]string{}
	nums := []int{}
	for _, pr := range prs {
		if !pr.bot {
			nums = append(nums, pr.Number)
		}
	}
	sort.Sort(sort.Reverse(sort.IntSlice(nums)))
	if len(nums) > 1000 {
		nums = nums[:1000]
	}
	owner, name, _ := strings.Cut(repo, "/")
	for len(nums) > 0 {
		n := min(50, len(nums))
		var q strings.Builder
		q.WriteString("query($owner:String!,$name:String!){repository(owner:$owner,name:$name){")
		for _, x := range nums[:n] {
			fmt.Fprintf(&q, "p%d:pullRequest(number:%d){number body} ", x, x)
		}
		q.WriteString("}}")
		nums = nums[n:]
		body, _ := json.Marshal(map[string]any{"query": q.String(), "variables": map[string]string{"owner": owner, "name": name}})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, githubAPI+"/graphql", bytes.NewReader(body))
		if err != nil {
			return out, err
		}
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "PocketProjects/"+Version)
		res, err := prHTTP.Do(req)
		if err != nil {
			return out, err
		}
		var ans struct {
			Data struct {
				Repository map[string]*struct {
					Number int    `json:"number"`
					Body   string `json:"body"`
				} `json:"repository"`
			} `json:"data"`
		}
		code := res.StatusCode
		if code == http.StatusOK {
			err = json.NewDecoder(res.Body).Decode(&ans)
		}
		res.Body.Close()
		if err != nil {
			return out, err
		}
		if code != http.StatusOK || ans.Data.Repository == nil {
			return out, fmt.Errorf("GitHub answered %d to the question for descriptions", code)
		}
		for _, x := range ans.Data.Repository {
			if x != nil {
				out[x.Number] = x.Body
			}
		}
	}
	return out, nil
}

// ---------- the OK ----------

func (s *Server) handlePageOK(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := s.accessOf(r)
	t, err := s.loadTeam(r, a, chi.URLParam(r, "ref"), needRead)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	st := s.releaseSettingsOf(ctx, t.ID)
	if !canOKPages(st, a, t.ID) {
		writeErr(w, http.StatusForbidden, "only the team's page approvers can give the OK (Team settings → Releases)")
		return
	}
	var in struct {
		Print string `json:"print"`
		OK    bool   `json:"ok"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	pages := s.pagesOf(ctx, t, s.pendingOf(ctx, t, false), 10*time.Minute)
	var ch *pageChange
	if pages != nil {
		for i := range pages.Changes {
			if pages.Changes[i].Print == in.Print {
				ch = &pages.Changes[i]
			}
		}
	}
	if ch == nil {
		writeErr(w, http.StatusConflict, "this page changed again or went live: look at the list once more")
		return
	}
	if in.OK {
		_, err = s.store.DB.ExecContext(ctx, `INSERT INTO page_oks (team_id, repo, print, label, ok_by, ok_at) VALUES (?,?,?,?,?,?)
			ON CONFLICT(team_id, repo, print) DO UPDATE SET label = excluded.label, ok_by = excluded.ok_by, ok_at = excluded.ok_at, closed_at = NULL
			WHERE page_oks.closed_at IS NOT NULL`, t.ID, pages.repo, ch.Print, ch.Label, a.uid, store.Now())
	} else {
		_, err = s.store.DB.ExecContext(ctx, `DELETE FROM page_oks WHERE team_id = ? AND repo = ? AND print = ?`, t.ID, pages.repo, ch.Print)
	}
	if err != nil {
		s.fail(w, err, "page")
		return
	}
	s.send(ctx, change{Kind: "team", TeamIDs: []int64{t.ID}, IDs: []int64{t.ID}, ActorID: a.uid})
	writeJSON(w, http.StatusOK, map[string]any{"ok": in.OK})
}

// aiPages: the page changes in a few words each, for Pocket AI.
func aiPages(p *pageChanges) map[string]any {
	list := []map[string]any{}
	for _, ch := range p.Changes {
		o := map[string]any{"page": ch.Label, "change": strings.Join(ch.Kinds, ", "), "ok_given": ch.OKAt != ""}
		if ch.Now != nil {
			o["seen_by"], o["marked_internal"] = ch.Now.Who, ch.Now.Internal
		} else if ch.Declared != "" {
			o["seen_by"] = ch.Declared
		}
		if ch.Was != nil && ch.Now != nil {
			o["before"] = map[string]any{"name": ch.Was.Label, "section": ch.Was.Section, "seen_by": ch.Was.Who, "marked_internal": ch.Was.Internal}
		}
		if len(ch.Replaces) > 0 {
			o["replaces"] = ch.Replaces
		}
		if len(ch.Warnings) > 0 {
			o["warnings"] = ch.Warnings
		}
		var from []string
		for _, pr := range ch.PRs {
			from = append(from, fmt.Sprintf("#%d", pr.Number))
			for _, i := range pr.Issues {
				from = append(from, i.Identifier)
			}
		}
		if len(from) > 0 {
			o["from"] = from
		}
		list = append(list, o)
	}
	return map[string]any{"changes": list, "waiting_for_ok": p.Waiting, "error": p.Error}
}
