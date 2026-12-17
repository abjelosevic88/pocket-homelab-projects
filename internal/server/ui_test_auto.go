package server

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// UI tests that start by themselves (a team switches it on; off by default):
// when a pull request attached to an issue is opened or gets new commits, a
// UI test of its branch is queued as the person who switched it on. It waits
// until the branch has been quiet for ten minutes (a newer push replaces the
// one waiting), never runs the same commit twice, and starts when the test
// machine is free; after six hours of trying it is given up.

const (
	autoTestQuiet  = 10 * time.Minute
	autoTestGiveUp = 6 * time.Hour
)

// autoUITest is told that a pull request of the issue was opened or got new
// commits (sha: its head commit, "" when not known). Quiet unless the team
// switched the automatic run on.
func (s *Server) autoUITest(ctx context.Context, is *store.Issue, branch, sha string) {
	if is == nil || branch == "" || is.DeletedAt != nil {
		return
	}
	st := s.store.GetTeamUITests(ctx, is.TeamID)
	if !st.Auto || st.AutoBy == nil {
		return
	}
	queued, err := s.store.QueueUITest(ctx, is.ID, branch, sha, *st.AutoBy, time.Now())
	if err != nil {
		s.log.Warn("ui test: queue", "issue", is.Identifier, "branch", branch, "err", err)
	} else if queued {
		s.log.Info("ui test queued", "issue", is.Identifier, "branch", branch, "sha", sha)
	}
}

// queueStep says what to do with a waiting UI test now: wait (the branch is
// not quiet yet), try to start it, or give_up (tried for too long).
func queueStep(q store.QueuedUITest, now time.Time) string {
	since := now.Sub(q.PushedAt)
	switch {
	case since < autoTestQuiet:
		return "wait"
	case since > autoTestQuiet+autoTestGiveUp:
		return "give_up"
	}
	return "try"
}

// startFailure reads why Pocket AI did not start a run: busy (something runs
// on the test machine: try again), later (it could not be asked: try again)
// or drop (it will never start as it is).
func startFailure(err error) string {
	m := aiAnswered.FindStringSubmatch(err.Error())
	if m == nil {
		return "later"
	}
	switch code, _ := strconv.Atoi(m[1]); {
	case code == http.StatusConflict:
		return "busy"
	case code >= 500 || code == http.StatusTooManyRequests:
		return "later"
	}
	return "drop"
}

// uiTestQueueJob runs every minute: it starts the waiting UI tests whose
// branch has been quiet long enough.
func (s *Server) uiTestQueueJob(ctx context.Context, now time.Time) {
	list, err := s.store.WaitingUITests(ctx)
	if err != nil {
		return
	}
	for _, q := range list {
		switch queueStep(q, now) {
		case "wait":
			continue
		case "give_up":
			s.dropQueued(ctx, q, "gave up: the test machine stayed busy")
			continue
		}
		s.startQueued(ctx, q)
	}
}

func (s *Server) dropQueued(ctx context.Context, q store.QueuedUITest, why string) {
	s.log.Info("ui test: not run by itself", "issue_id", q.IssueID, "branch", q.Branch, "why", why)
	_ = s.store.CloseQueuedUITest(ctx, q.ID, "dropped", why, 0)
}

// startQueued tries to start one waiting UI test.
func (s *Server) startQueued(ctx context.Context, q store.QueuedUITest) {
	is, err := s.store.GetIssue(ctx, q.IssueID, q.UserID)
	if err != nil || is.DeletedAt != nil {
		s.dropQueued(ctx, q, "the issue is gone")
		return
	}
	if !s.store.GetTeamUITests(ctx, is.TeamID).Auto {
		s.dropQueued(ctx, q, "switched off")
		return
	}
	u, err := s.store.GetUser(ctx, q.UserID)
	if err != nil {
		s.dropQueued(ctx, q, "the person it runs as is gone")
		return
	}
	a := s.accessFor(ctx, u.ID)
	if !a.can(is.TeamID, needWrite) {
		s.dropQueued(ctx, q, "the person it runs as may not deploy in this team")
		return
	}
	if !slices.Contains(s.prBranches(ctx, is.ID), q.Branch) {
		s.dropQueued(ctx, q, "the pull request is no longer open")
		return
	}
	host, cwd, err := s.deployWhere(ctx, is, u.ID)
	if err != nil || cwd == "" {
		s.dropQueued(ctx, q, "no code folder")
		return
	}
	sb, err := s.siblingFor(ctx, u, aiApp)
	if err != nil {
		s.dropQueued(ctx, q, "Pocket AI is not connected: "+err.Error())
		return
	}
	var info struct {
		Configured bool `json:"configured"`
		Config     struct {
			Test []string `json:"test"`
		} `json:"config"`
	}
	where := url.Values{"host_id": {strconv.FormatInt(host, 10)}, "cwd": {cwd}}
	if err := sb.call(ctx, http.MethodGet, "/api/v1/link/deploy?"+where.Encode(), nil, &info); err != nil {
		if startFailure(err) == "drop" {
			s.dropQueued(ctx, q, err.Error())
		} else {
			s.store.RetryQueuedUITest(ctx, q.ID, err.Error())
		}
		return
	}
	if !info.Configured || len(info.Config.Test) == 0 {
		s.dropQueued(ctx, q, "the project has no UI test set up")
		return
	}
	in := deployStart{Branch: q.Branch, Test: true, Auto: true}
	var raw map[string]any
	if err := sb.call(ctx, http.MethodPost, "/api/v1/link/deploys", s.deployBody(ctx, is, a.ids(), host, cwd, in), &raw); err != nil {
		if startFailure(err) == "drop" {
			s.dropQueued(ctx, q, err.Error())
		} else {
			s.store.RetryQueuedUITest(ctx, q.ID, err.Error()) // busy: stays queued
		}
		return
	}
	d := s.deployStarted(ctx, is, u.ID, in, raw)
	var id int64
	if d != nil {
		id = d.ID
	}
	_ = s.store.CloseQueuedUITest(ctx, q.ID, "started", "", id)
	s.log.Info("ui test started by itself", "issue", is.Identifier, "branch", q.Branch, "deploy", id)
}
