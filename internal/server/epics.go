package server

// Epics: an issue marked is_epic holds other issues of its team (their
// epic_id). Area (project) → epic → issue → sub-issue.

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// epicSwitched follows an issue becoming an epic or stopping being one.
// Becoming one, its sub-issues of the same team become the epic's issues
// (people used a parent with sub-issues as a container). Stopping, its
// issues without a parent become its sub-issues again; the others just
// leave the epic.
func (s *Server) epicSwitched(ctx context.Context, a *access, who actor, is *store.Issue) {
	self := json.RawMessage(strconv.FormatInt(is.ID, 10))
	none := json.RawMessage("null")
	if is.IsEpic {
		subs, _, _ := s.store.ListIssues(ctx, store.IssueFilter{ParentID: is.ID, AllowedTeamIDs: []int64{is.TeamID}, ViewerID: a.uid, Archived: "include", Limit: 5000})
		for _, sub := range subs {
			if _, err := s.updateIssue(ctx, a, who, sub, issueInput{ParentID: &none, EpicID: &self}); err != nil {
				s.log.Warn("epic: move sub-issue in", "epic", is.Identifier, "issue", sub.Identifier, "err", err)
			}
		}
		return
	}
	members, _, _ := s.store.ListIssues(ctx, store.IssueFilter{EpicIDs: []int64{is.ID}, AllowedTeamIDs: []int64{is.TeamID}, ViewerID: a.uid, Archived: "include", Limit: 5000})
	for _, m := range members {
		in := issueInput{EpicID: &none}
		if m.ParentID == nil {
			in.ParentID = &self
		}
		if _, err := s.updateIssue(ctx, a, who, m, in); err != nil {
			s.log.Warn("epic: release issue", "epic", is.Identifier, "issue", m.Identifier, "err", err)
		}
	}
}
