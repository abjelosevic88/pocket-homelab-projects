package server

import (
	"context"
	"fmt"
	"net/url"
	"time"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// Engineer tested by itself (Team settings → Releases → "Tick Engineer
// tested when the checks pass"): a done issue whose pull requests are all
// merged, and whose checks (check runs and commit statuses on each one's last
// commit) all passed, is ticked as tested by its checks. An issue without
// checks, with a failed one or with a pull request still open stays for the
// engineer to tick. Each issue is read at most every 6 hours.

const autoTestEvery = 6 * time.Hour

func (s *Server) autoTest(ctx context.Context, team *store.Team, limit int) {
	st := s.releaseSettingsOf(ctx, team.ID)
	tok := s.store.TeamGitHubToken(ctx, team.ID)
	if !st.Enabled || !st.AutoTested || tok == "" {
		return
	}
	rows, err := s.store.DB.QueryContext(ctx, `SELECT i.id FROM issues i JOIN workflow_states ws ON ws.id = i.state_id
		LEFT JOIN issue_ship sh ON sh.issue_id = i.id
		WHERE i.team_id = ? AND i.deleted_at IS NULL AND i.is_epic = 0 AND ws.type = 'completed'
		  AND sh.tested_at IS NULL AND sh.told_at IS NULL AND COALESCE(sh.no_release, 0) = 0
		  AND (sh.ci_read_at IS NULL OR sh.ci_read_at < ?) AND COALESCE(i.completed_at, '') >= ?
		  AND EXISTS (SELECT 1 FROM attachments a WHERE a.issue_id = i.id AND a.kind = 'pull_request')
		ORDER BY sh.ci_read_at IS NOT NULL, sh.ci_read_at, i.id DESC LIMIT ?`,
		team.ID, time.Now().Add(-autoTestEvery).UTC().Format(time.RFC3339Nano), st.Since, limit)
	if err != nil {
		return
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		passed, why := s.issueChecksPassed(ctx, tok, id)
		_, _ = s.store.DB.ExecContext(ctx, `INSERT OR IGNORE INTO issue_ship (issue_id, updated_at) VALUES (?, ?)`, id, store.Now())
		_, _ = s.store.DB.ExecContext(ctx, `UPDATE issue_ship SET ci_read_at = ? WHERE issue_id = ?`, store.Now(), id)
		if !passed {
			continue
		}
		res, err := s.store.DB.ExecContext(ctx, `UPDATE issue_ship SET tested_at = ?, tested_by = NULL, tested_ci = 'checks', updated_at = ? WHERE issue_id = ? AND tested_at IS NULL`, store.Now(), store.Now(), id)
		if err != nil {
			continue
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue
		}
		iid := id
		_ = s.store.AddHistory(ctx, store.History{IssueID: &iid, ActorApp: "checks", Field: "tested", ToValue: "1", ToLabel: why})
		ids := []int64{id}
		var parent *int64
		_ = s.store.DB.QueryRowContext(ctx, `SELECT parent_id FROM issues WHERE id = ?`, id).Scan(&parent)
		if parent != nil {
			ids = append(ids, *parent)
		}
		s.send(ctx, change{Kind: "issue", TeamIDs: []int64{team.ID}, IDs: ids})
	}
}

// issueChecksPassed: all the issue's pull requests are merged (closed ones
// left aside) and every check on each one passed.
func (s *Server) issueChecksPassed(ctx context.Context, tok string, issueID int64) (bool, string) {
	rows, err := s.store.DB.QueryContext(ctx, `SELECT url, state FROM attachments WHERE issue_id = ? AND kind = 'pull_request'`, issueID)
	if err != nil {
		return false, ""
	}
	type pr struct {
		ref   prRef
		state string
	}
	var prs []pr
	for rows.Next() {
		var u, state string
		if rows.Scan(&u, &state) != nil {
			continue
		}
		if ref, ok := parsePRURL(u); ok {
			prs = append(prs, pr{ref, state})
		}
	}
	rows.Close()
	merged := 0
	for _, p := range prs {
		switch p.state {
		case "merged":
			merged++
		case "closed":
		default: // open or draft: not done
			return false, ""
		}
	}
	if merged == 0 {
		return false, ""
	}
	c, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	for _, p := range prs {
		if p.state != "merged" {
			continue
		}
		repo := "/repos/" + url.PathEscape(p.ref.Owner) + "/" + url.PathEscape(p.ref.Repo)
		var head struct {
			Merged bool `json:"merged"`
			Head   struct {
				SHA string `json:"sha"`
			} `json:"head"`
		}
		if err := githubGet(c, tok, fmt.Sprintf("%s/pulls/%d", repo, p.ref.Number), &head); err != nil || !head.Merged || head.Head.SHA == "" {
			return false, ""
		}
		checks, errs := githubChecks(c, tok, repo, head.Head.SHA)
		if len(errs) > 0 || checksRollup(checks) != "passed" {
			return false, ""
		}
	}
	if merged == 1 {
		return true, "checks passed"
	}
	return true, fmt.Sprintf("checks passed on %d pull requests", merged)
}
