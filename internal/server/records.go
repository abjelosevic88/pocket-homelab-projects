package server

import (
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// Listed fields only (pocket:records, docs/records.md in pocket-homelab-core):
// what a reader that only analyses (Pocket Insights) may read of the
// projects and issues a person sees, and the time they logged. The SDK sends
// every record cut down to the fields listed here: names, status, dates,
// counts, time and the ids that link records together (and to Pocket
// Contacts and Pocket Time). Descriptions, project content and updates,
// comments, docs, notes, attachments, pull requests, panels and web links
// never leave the app.

var (
	projectRecordFields = []string{
		"id", "name", "status", "health", "priority", "teams[]", "lead_is_me", "source_app",
		"start_date", "target_date", "created_at", "updated_at", "started_at", "completed_at", "canceled_at",
		"progress.total", "progress.started", "progress.completed", "progress.canceled", "progress.percent",
		"progress.points", "progress.completed_points", "issues_blocked", "minutes", "contacts[].contact_id",
	}
	issueRecordFields = []string{
		"id", "identifier", "title", "team", "project_id", "milestone_id", "cycle_id", "parent_id",
		"status", "state_type", "priority", "estimate", "labels[]", "assigned_to_me", "created_by_me", "source_app",
		"due_date", "created_at", "updated_at", "started_at", "completed_at", "canceled_at", "archived_at",
		"blocked_by", "blocking", "sub_total", "sub_done", "comments", "attachments", "minutes",
	}
	timeRecordFields = []string{
		"id", "issue_id", "issue", "project_id", "spent_on", "minutes", "began_at", "created_at", "source", "external_id",
	}
)

// records is the route's declaration; its Kinds are filled per server
// (s.recordsRoute), the package value serves linkAllows and the manifest.
var records = &core.Records{
	Schema: "1",
	Meta: func(*http.Request) (map[string]any, error) {
		return map[string]any{"app": "pocket-projects", "version": Version}, nil
	},
	Kinds: []core.RecordKind{
		{Kind: "project", Fields: projectRecordFields},
		{Kind: "issue", Fields: issueRecordFields},
		{Kind: "time_entry", Fields: timeRecordFields},
	},
}

func init() {
	extraRoutes = append(extraRoutes, func(s *Server, r chi.Router) {
		r.Get("/pocket/records", s.recordsRoute().Handler())
	})
}

type projectRecord struct {
	ID            int64                 `json:"id"`
	Name          string                `json:"name"`
	Status        string                `json:"status"`
	Health        string                `json:"health"`
	Priority      int                   `json:"priority"`
	Teams         []string              `json:"teams"`
	LeadIsMe      bool                  `json:"lead_is_me"`
	SourceApp     string                `json:"source_app"`
	StartDate     string                `json:"start_date"`
	TargetDate    string                `json:"target_date"`
	CreatedAt     string                `json:"created_at"`
	UpdatedAt     string                `json:"updated_at"`
	StartedAt     *string               `json:"started_at"`
	CompletedAt   *string               `json:"completed_at"`
	CanceledAt    *string               `json:"canceled_at"`
	Progress      store.ProjectProgress `json:"progress"`
	IssuesBlocked int                   `json:"issues_blocked"` // open issues blocked by another
	Minutes       int                   `json:"minutes"`        // time logged on its issues
	Contacts      []recordContact       `json:"contacts"`
}

// recordContact is a person from Pocket Contacts on a project: only the id.
type recordContact struct {
	ContactID string `json:"contact_id"`
}

type issueRecord struct {
	ID           int64    `json:"id"`
	Identifier   string   `json:"identifier"`
	Title        string   `json:"title"`
	Team         string   `json:"team"`
	ProjectID    *int64   `json:"project_id"`
	MilestoneID  *int64   `json:"milestone_id"`
	CycleID      *int64   `json:"cycle_id"`
	ParentID     *int64   `json:"parent_id"`
	Status       string   `json:"status"`
	StateType    string   `json:"state_type"`
	Priority     int      `json:"priority"`
	Estimate     *float64 `json:"estimate"`
	Labels       []string `json:"labels"`
	AssignedToMe bool     `json:"assigned_to_me"`
	CreatedByMe  bool     `json:"created_by_me"`
	SourceApp    string   `json:"source_app"`
	DueDate      string   `json:"due_date"`
	CreatedAt    string   `json:"created_at"`
	UpdatedAt    string   `json:"updated_at"`
	StartedAt    *string  `json:"started_at"`
	CompletedAt  *string  `json:"completed_at"`
	CanceledAt   *string  `json:"canceled_at"`
	ArchivedAt   *string  `json:"archived_at"`
	BlockedBy    int      `json:"blocked_by"`
	Blocking     int      `json:"blocking"`
	SubTotal     int      `json:"sub_total"`
	SubDone      int      `json:"sub_done"`
	Comments     int      `json:"comments"`
	Attachments  int      `json:"attachments"`
	Minutes      int      `json:"minutes"`
}

type timeRecord struct {
	ID         int64  `json:"id"`
	IssueID    int64  `json:"issue_id"`
	Issue      string `json:"issue"` // its identifier (WEB-12)
	ProjectID  *int64 `json:"project_id"`
	SpentOn    string `json:"spent_on"`
	Minutes    int    `json:"minutes"`
	BeganAt    string `json:"began_at"`
	CreatedAt  string `json:"created_at"`
	Source     string `json:"source"`      // the Pocket app that logged it ("" = here)
	ExternalID string `json:"external_id"` // its id there (a Pocket Time entry)
}

// recordsRoute is records with this server's listings.
func (s *Server) recordsRoute() *core.Records {
	rs := *records
	rs.Kinds = []core.RecordKind{
		{Kind: "project", Fields: projectRecordFields, List: s.listProjectRecords},
		{Kind: "issue", Fields: issueRecordFields, List: s.listIssueRecords},
		{Kind: "time_entry", Fields: timeRecordFields, List: s.listTimeRecords},
	}
	return &rs
}

// recordIssues are the issues of the person's teams (as GET /issues sees
// them: archived and snoozed ones too, not the trash).
func (s *Server) recordIssues(r *http.Request, a *access) ([]*store.Issue, error) {
	if len(a.teams) == 0 {
		return nil, nil
	}
	list, _, err := s.store.ListIssues(r.Context(), store.IssueFilter{AllowedTeamIDs: a.ids(), ViewerID: a.uid, Archived: "include", Snoozed: "include", Sort: "created", Limit: 1000000})
	return list, err
}

// listProjectRecords lists the projects of the person's teams.
func (s *Server) listProjectRecords(r *http.Request) (map[string]any, error) {
	ctx, a := r.Context(), s.accessOf(r)
	out := map[string]any{}
	if len(a.teams) == 0 {
		return out, nil
	}
	list, err := s.store.ListProjects(ctx, store.ProjectFilter{AllowedTeamIDs: a.ids()})
	if err != nil {
		return nil, err
	}
	issues, err := s.recordIssues(r, a)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(issues))
	for _, is := range issues {
		ids = append(ids, is.ID)
	}
	mins := s.store.TimeTotals(ctx, ids)
	blocked, minutes := map[int64]int{}, map[int64]int{}
	for _, is := range issues {
		if is.ProjectID == nil {
			continue
		}
		minutes[*is.ProjectID] += mins[is.ID]
		if is.BlockedBy > 0 && is.StateType != "completed" && is.StateType != "canceled" {
			blocked[*is.ProjectID]++
		}
	}
	teams := s.teamKeys(r, a)
	for _, p := range list {
		keys := []string{}
		for _, t := range p.TeamIDs {
			if k := teams[t]; k != "" {
				keys = append(keys, k)
			}
		}
		contacts := []recordContact{}
		if cl, err := s.store.ContactLinks(ctx, p.ID, 0); err == nil {
			for _, c := range cl {
				if c.ContactID != "" {
					contacts = append(contacts, recordContact{ContactID: c.ContactID})
				}
			}
		}
		out[strconv.FormatInt(p.ID, 10)] = projectRecord{ID: p.ID, Name: p.Name, Status: p.Status, Health: p.Health, Priority: p.Priority,
			Teams: keys, LeadIsMe: p.LeadID != nil && *p.LeadID == a.uid, SourceApp: p.SourceApp, StartDate: p.StartDate, TargetDate: p.TargetDate,
			CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt, StartedAt: p.StartedAt, CompletedAt: p.CompletedAt, CanceledAt: p.CanceledAt,
			Progress: p.Progress, IssuesBlocked: blocked[p.ID], Minutes: minutes[p.ID], Contacts: contacts}
	}
	return out, nil
}

// listIssueRecords lists the issues of the person's teams.
func (s *Server) listIssueRecords(r *http.Request) (map[string]any, error) {
	ctx, a := r.Context(), s.accessOf(r)
	out := map[string]any{}
	issues, err := s.recordIssues(r, a)
	if err != nil || len(issues) == 0 {
		return out, err
	}
	ids := make([]int64, 0, len(issues))
	for _, is := range issues {
		ids = append(ids, is.ID)
	}
	mins := s.store.TimeTotals(ctx, ids)
	stateName, labelName := map[int64]string{}, map[int64]string{}
	if states, err := s.store.StatesOf(ctx, a.ids()); err == nil {
		for _, st := range states {
			stateName[st.ID] = st.Name
		}
	}
	if labels, err := s.store.LabelsOf(ctx, a.ids()); err == nil {
		for _, l := range labels {
			labelName[l.ID] = l.Name
		}
	}
	teams := s.teamKeys(r, a)
	for _, is := range issues {
		labels := []string{}
		for _, id := range is.LabelIDs {
			if n := labelName[id]; n != "" {
				labels = append(labels, n)
			}
		}
		out[strconv.FormatInt(is.ID, 10)] = issueRecord{ID: is.ID, Identifier: is.Identifier, Title: is.Title, Team: teams[is.TeamID],
			ProjectID: is.ProjectID, MilestoneID: is.MilestoneID, CycleID: is.CycleID, ParentID: is.ParentID,
			Status: stateName[is.StateID], StateType: is.StateType, Priority: is.Priority, Estimate: is.Estimate, Labels: labels,
			AssignedToMe: is.AssigneeID != nil && *is.AssigneeID == a.uid, CreatedByMe: is.CreatorID != nil && *is.CreatorID == a.uid,
			SourceApp: is.SourceApp, DueDate: is.DueDate, CreatedAt: is.CreatedAt, UpdatedAt: is.UpdatedAt, StartedAt: is.StartedAt,
			CompletedAt: is.CompletedAt, CanceledAt: is.CanceledAt, ArchivedAt: is.ArchivedAt, BlockedBy: is.BlockedBy, Blocking: is.Blocking,
			SubTotal: is.SubTotal, SubDone: is.SubDone, Comments: is.Comments, Attachments: is.Attachments, Minutes: mins[is.ID]}
	}
	return out, nil
}

// listTimeRecords lists the time the person logged on their teams' issues.
func (s *Server) listTimeRecords(r *http.Request) (map[string]any, error) {
	ctx, a := r.Context(), s.accessOf(r)
	out := map[string]any{}
	if len(a.teams) == 0 {
		return out, nil
	}
	entries, err := s.store.TimeEntriesBetween(ctx, a.ids(), a.uid, "0000-01-01", "9999-12-31")
	if err != nil || len(entries) == 0 {
		return out, err
	}
	issues, err := s.recordIssues(r, a)
	if err != nil {
		return nil, err
	}
	byID := map[int64]*store.Issue{}
	for _, is := range issues {
		byID[is.ID] = is
	}
	for _, e := range entries {
		rec := timeRecord{ID: e.ID, IssueID: e.IssueID, SpentOn: e.SpentOn, Minutes: e.Minutes, BeganAt: e.BeganAt,
			CreatedAt: e.CreatedAt, Source: e.Source, ExternalID: e.ExternalID}
		if is := byID[e.IssueID]; is != nil {
			rec.Issue, rec.ProjectID = is.Identifier, is.ProjectID
		}
		out[strconv.FormatInt(e.ID, 10)] = rec
	}
	return out, nil
}

// teamKeys names the person's teams by key (WEB).
func (s *Server) teamKeys(r *http.Request, a *access) map[int64]string {
	out := map[int64]string{}
	if teams, err := s.store.ListTeams(r.Context(), a.uid); err == nil {
		for _, t := range teams {
			if _, ok := a.teams[t.ID]; ok {
				out[t.ID] = t.Key
			}
		}
	}
	return out
}
