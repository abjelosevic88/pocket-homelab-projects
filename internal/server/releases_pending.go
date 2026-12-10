package server

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// The next release: what is merged on the development branch since the last
// release (on its way to production with the next push), and the pull
// requests that belong to no issue (in the next release or in a past one) —
// they can be linked to an issue, or ignored when they are not for users.

func init() {
	extraRoutes = append(extraRoutes, func(s *Server, r chi.Router) {
		r.Get("/teams/{ref}/releases/{id}/prs", s.handleReleasePRs)
		r.Post("/teams/{ref}/prs/link", s.handleLinkReleasePR)
		r.Post("/teams/{ref}/prs/ignore", s.handleIgnoreReleasePR)
	})
}

// pendingCache keeps each team's next release for a while (GitHub is asked
// again by the release loop, Check GitHub now, or after 10 minutes).
var pendingCache sync.Map // team id → *pendingRelease

type pendingRelease struct {
	Repo   string `json:"repo"`
	Base   string `json:"base"`   // the last release's tag
	Branch string `json:"branch"` // the development branch
	At     string `json:"at"`
	Error  string `json:"error"`
	prs    []relPR
	texts  []string
}

// pendingOf answers the team's next release (from the cache unless refresh or old).
func (s *Server) pendingOf(ctx context.Context, team *store.Team, refresh bool) *pendingRelease {
	if v, ok := pendingCache.Load(team.ID); ok && !refresh {
		p := v.(*pendingRelease)
		if at, err := time.Parse(time.RFC3339Nano, p.At); err == nil && time.Since(at) < 10*time.Minute {
			return p
		}
	}
	p := s.readPending(ctx, team)
	if p != nil {
		pendingCache.Store(team.ID, p)
	}
	return p
}

func (s *Server) readPending(ctx context.Context, team *store.Team) *pendingRelease {
	st := s.releaseSettingsOf(ctx, team.ID)
	tok := s.store.TeamGitHubToken(ctx, team.ID)
	if !st.Enabled || st.Repo == "" || tok == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	p := &pendingRelease{Repo: st.Repo, Branch: st.Branch, At: store.Now()}
	if p.Branch == "" {
		var repo struct {
			DefaultBranch string `json:"default_branch"`
		}
		if err := githubGet(ctx, tok, "/repos/"+st.Repo, &repo); err != nil {
			p.Error = "reading the repository: " + err.Error()
			return p
		}
		p.Branch = repo.DefaultBranch
	}
	_ = s.store.DB.QueryRowContext(ctx, `SELECT version FROM releases WHERE team_id = ? AND repo = ? ORDER BY published_at DESC, id DESC LIMIT 1`, team.ID, st.Repo).Scan(&p.Base)
	if p.Base == "" {
		var latest ghRelease
		if err := githubGet(ctx, tok, "/repos/"+st.Repo+"/releases/latest", &latest); err != nil {
			p.Error = "no release yet to compare the development branch with"
			return p
		}
		p.Base = latest.TagName
	}
	messages, err := compareMessages(ctx, tok, st.Repo, p.Base, p.Branch)
	if err != nil {
		p.Error = err.Error()
		return p
	}
	p.prs, p.texts = parseMerges(st.Repo, messages)
	return p
}

// matched copies the next release's pull requests with their issues as they are linked now.
func (s *Server) pendingMatched(ctx context.Context, team *store.Team, p *pendingRelease) ([]relPR, []int64) {
	prs := make([]relPR, len(p.prs))
	for i, pr := range p.prs {
		pr.IssueIDs = []int64{}
		prs[i] = pr
	}
	issues := s.matchMerges(ctx, team, prs, p.texts)
	s.markIgnored(ctx, team.ID, p.Repo, prs)
	return prs, issues
}

// markIgnored sets Ignored on the pull requests the team ignored (bots always are).
func (s *Server) markIgnored(ctx context.Context, teamID int64, repo string, prs []relPR) {
	ignored := map[int]bool{}
	rows, err := s.store.DB.QueryContext(ctx, `SELECT number FROM release_prs WHERE team_id = ? AND repo = ? AND ignored = 1`, teamID, repo)
	if err == nil {
		for rows.Next() {
			var n int
			if rows.Scan(&n) == nil {
				ignored[n] = true
			}
		}
		rows.Close()
	}
	for i := range prs {
		prs[i].Ignored = prs[i].bot || ignored[prs[i].Number]
	}
}

// unlinked: the pull requests that belong to no issue and are not ignored.
func unlinked(prs []relPR) []relPR {
	out := []relPR{}
	for _, pr := range prs {
		if len(pr.IssueIDs) == 0 && !pr.Ignored {
			out = append(out, pr)
		}
	}
	return out
}

// releasePRs loads a release's pull requests with their issues as linked now.
func (s *Server) releasePRs(ctx context.Context, team *store.Team, relID int64) (string, []relPR, error) {
	rows, err := s.store.DB.QueryContext(ctx, `SELECT repo, number, title, branch, ignored FROM release_prs WHERE team_id = ? AND release_id = ? ORDER BY number`, team.ID, relID)
	if err != nil {
		return "", nil, err
	}
	defer rows.Close()
	var repo string
	prs := []relPR{}
	for rows.Next() {
		var pr relPR
		if err := rows.Scan(&repo, &pr.Number, &pr.Title, &pr.Branch, &pr.Ignored); err != nil {
			return "", nil, err
		}
		pr.URL = fmt.Sprintf("https://github.com/%s/pull/%d", repo, pr.Number)
		pr.IssueIDs = []int64{}
		prs = append(prs, pr)
	}
	if err := rows.Err(); err != nil {
		return "", nil, err
	}
	s.matchMerges(ctx, team, prs, nil)
	return repo, prs, nil
}

// unlinkedCounts counts each release's pull requests without an issue.
func (s *Server) unlinkedCounts(ctx context.Context, team *store.Team) map[int64]int {
	out := map[int64]int{}
	rows, err := s.store.DB.QueryContext(ctx, `SELECT release_id, repo, number, title, branch FROM release_prs WHERE team_id = ? AND release_id IS NOT NULL AND ignored = 0`, team.ID)
	if err != nil {
		return out
	}
	type item struct {
		rel int64
		pr  relPR
	}
	var items []item
	for rows.Next() {
		var it item
		var repo string
		if rows.Scan(&it.rel, &repo, &it.pr.Number, &it.pr.Title, &it.pr.Branch) == nil {
			it.pr.URL = fmt.Sprintf("https://github.com/%s/pull/%d", repo, it.pr.Number)
			it.pr.IssueIDs = []int64{}
			items = append(items, it)
		}
	}
	rows.Close()
	prs := make([]relPR, len(items))
	for i := range items {
		prs[i] = items[i].pr
	}
	s.matchMerges(ctx, team, prs, nil)
	for i, pr := range prs {
		if len(pr.IssueIDs) == 0 {
			out[items[i].rel]++
		}
	}
	return out
}

func (s *Server) handleReleasePRs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, err := s.loadTeam(r, s.accessOf(r), chi.URLParam(r, "ref"), needRead)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	_, prs, err := s.releasePRs(ctx, t, idParam(r, "id"))
	if err != nil {
		s.fail(w, err, "release")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"prs": prs})
}

type prRefIn struct {
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	Title  string `json:"title"`
	Branch string `json:"branch"`
}

func (in prRefIn) check() error {
	if !repoNameRe.MatchString(in.Repo) || in.Number <= 0 {
		return badRequest("say which pull request: repo (owner/name) and number")
	}
	return nil
}

// handleLinkReleasePR links a merged pull request to an issue; when the pull
// request already went out in a release, the issue is live in it from now.
func (s *Server) handleLinkReleasePR(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := s.accessOf(r)
	t, err := s.loadTeam(r, a, chi.URLParam(r, "ref"), needWrite)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	var in struct {
		prRefIn
		Issue string `json:"issue"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := in.check(); err != nil {
		s.fail(w, err, "pull request")
		return
	}
	is, err := s.loadIssue(r, a, in.Issue, needWrite)
	if err != nil || is.TeamID != t.ID {
		writeErr(w, http.StatusBadRequest, "choose an issue of "+t.Name)
		return
	}
	prURL := fmt.Sprintf("https://github.com/%s/pull/%d", in.Repo, in.Number)
	title := firstNonEmpty(in.Title, fmt.Sprintf("%s #%d", in.Repo, in.Number))
	var rel struct {
		id      *int64
		version string
	}
	var relID int64
	if err := s.store.DB.QueryRowContext(ctx, `SELECT p.release_id, rl.version, p.title FROM release_prs p JOIN releases rl ON rl.id = p.release_id
		WHERE p.team_id = ? AND p.repo = ? AND p.number = ?`, t.ID, in.Repo, in.Number).Scan(&relID, &rel.version, &title); err == nil {
		rel.id = &relID
	}
	s.attachGit(ctx, is, &store.Attachment{Kind: "pull_request", Title: title, Subtitle: fmt.Sprintf("%s #%d · merged", in.Repo, in.Number),
		URL: prURL, ExtApp: "git", ExtID: prURL, State: "merged", CreatedBy: ptr(a.uid),
		Meta: []byte(fmt.Sprintf(`{"number":%d,"repo":%q,"branch":%q,"linked":true}`, in.Number, in.Repo, in.Branch))})
	live := ""
	if rel.id != nil {
		if len(s.markReleased(ctx, t, *rel.id, rel.version, []int64{is.ID}, false)) > 0 {
			live = rel.version
		}
	}
	s.send(ctx, change{Kind: "issue", TeamIDs: []int64{t.ID}, IDs: []int64{is.ID}, ActorID: a.uid})
	writeJSON(w, http.StatusOK, map[string]any{"issue": is.Identifier, "live_in": live})
}

func (s *Server) handleIgnoreReleasePR(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, err := s.loadTeam(r, s.accessOf(r), chi.URLParam(r, "ref"), needWrite)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	var in struct {
		prRefIn
		Ignored bool `json:"ignored"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if err := in.check(); err != nil {
		s.fail(w, err, "pull request")
		return
	}
	if _, err := s.store.DB.ExecContext(ctx, `INSERT INTO release_prs (team_id, repo, number, title, branch, ignored, created_at) VALUES (?,?,?,?,?,?,?)
		ON CONFLICT(team_id, repo, number) DO UPDATE SET ignored = excluded.ignored`, t.ID, in.Repo, in.Number, in.Title, in.Branch, in.Ignored, store.Now()); err != nil {
		s.fail(w, err, "pull request")
		return
	}
	s.send(ctx, change{Kind: "team", TeamIDs: []int64{t.ID}, IDs: []int64{t.ID}})
	writeJSON(w, http.StatusOK, map[string]any{"ignored": in.Ignored})
}
