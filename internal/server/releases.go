package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// Releases: what happens to an issue after "Done".
//
//   - Released: a release published on GitHub (the production push, e.g.
//     v3.17.1) reaches the team's git webhook (or is found by asking GitHub
//     every few minutes, for a box GitHub can't reach); the commits between the previous
//     release and this one name the merged pull requests, and every issue they
//     belong to is marked released in that version. Nobody ticks anything.
//   - Slack: right after, the team's release channel gets "New release on
//     production – v3.17.1 … these issues are now live".
//   - Tested: one tick by whoever checked it (who and when are kept). An issue
//     with sub-issues counts as tested once all of them are.
//   - Users told: one tick, only for the team's announcers (or its admins when
//     none are set), and only once the issue is both tested and released.
//   - Requested by: a client of the team (plus which user there) or internal.
//
// The team's Releases tab lists what is ready to announce, what is done but
// still waiting, and the release history.

func init() {
	extraRoutes = append(extraRoutes, func(s *Server, r chi.Router) {
		r.Get("/teams/{ref}/releases", s.handleReleasesView)
		r.Get("/teams/{ref}/releases/settings", s.handleReleaseSettings)
		r.Put("/teams/{ref}/releases/settings", s.handlePutReleaseSettings)
		r.Post("/teams/{ref}/releases/import", s.handleImportReleases)
		r.Post("/teams/{ref}/releases/check", s.handleCheckReleases)
		r.Post("/teams/{ref}/releases/{id}/told", s.handleReleaseTold)
		r.Post("/teams/{ref}/releases/{id}/slack", s.handleReleaseSlack)
		r.Get("/teams/{ref}/clients", s.handleClients)
		r.Post("/teams/{ref}/clients", s.handleAddClient)
		r.Patch("/teams/{ref}/clients/{id}", s.handleRenameClient)
		r.Delete("/teams/{ref}/clients/{id}", s.handleDeleteClient)
		r.Get("/issues/{ref}/release", s.handleIssueRelease)
		r.Put("/issues/{ref}/release", s.handlePutIssueRelease)
	})
}

// releaseAsync: a release webhook is answered at once and worked on after
// (reading the commits can take a while); tests run it in line.
var releaseAsync = true

// ---------- settings ----------

type releaseSettings struct {
	Enabled        bool    `json:"enabled"`
	Repo           string  `json:"repo"`
	SlackChannelID *int64  `json:"slack_channel_id"`
	Announcers     []int64 `json:"announcers"`
	Since          string  `json:"since"`
	Branch         string  `json:"branch"`      // development branch ('' = the repository's default)
	SkipLabels     []int64 `json:"skip_labels"` // issues with one of these labels need no release
	// User testing: who ticks "User tested" (none = no user testing: tested by
	// the engineer is enough) and how many days they have for it.
	Testers  []int64   `json:"testers"`
	TestDays int       `json:"test_days"`
	FlagEnvs []flagEnv `json:"flag_envs"` // where feature flags are read (none = no flags)
	// AutoTested: Engineer tested is ticked by itself once all of a done
	// issue's pull requests are merged and their checks passed.
	AutoTested bool `json:"auto_tested"`
	// TestEmail: the testers' daily list also goes by e-mail (when the server can send it).
	TestEmail bool `json:"test_email"`
	// Page changes (page_changes.go): the file the app's menu is written in
	// ('' = not tracked), and who gives the OK (none = the team's admins).
	PageFile      string  `json:"page_file"`
	PageApprovers []int64 `json:"page_approvers"`
}

// userTesting: the team's issues need a user test before they are announced.
func (st releaseSettings) userTesting() bool { return len(st.Testers) > 0 }

func (s *Server) releaseSettingsOf(ctx context.Context, teamID int64) releaseSettings {
	var st releaseSettings
	var ch sql.NullInt64
	var ann, skip, testers, envs, approvers string
	err := s.store.DB.QueryRowContext(ctx, `SELECT enabled, repo, slack_channel_id, announcers, since, branch, skip_labels, testers, test_days, flag_envs, auto_tested, test_email, page_file, page_approvers FROM team_releases WHERE team_id = ?`, teamID).
		Scan(&st.Enabled, &st.Repo, &ch, &ann, &st.Since, &st.Branch, &skip, &testers, &st.TestDays, &envs, &st.AutoTested, &st.TestEmail, &st.PageFile, &approvers)
	if err != nil {
		return releaseSettings{Announcers: []int64{}, SkipLabels: []int64{}, Testers: []int64{}, TestDays: 7, FlagEnvs: []flagEnv{}, TestEmail: true, PageApprovers: []int64{}}
	}
	_ = json.Unmarshal([]byte(approvers), &st.PageApprovers)
	if st.PageApprovers == nil {
		st.PageApprovers = []int64{}
	}
	_ = json.Unmarshal([]byte(testers), &st.Testers)
	if st.Testers == nil {
		st.Testers = []int64{}
	}
	_ = json.Unmarshal([]byte(envs), &st.FlagEnvs)
	if st.FlagEnvs == nil {
		st.FlagEnvs = []flagEnv{}
	}
	if st.TestDays < 1 {
		st.TestDays = 7
	}
	_ = json.Unmarshal([]byte(skip), &st.SkipLabels)
	if st.SkipLabels == nil {
		st.SkipLabels = []int64{}
	}
	if ch.Valid {
		st.SlackChannelID = &ch.Int64
	}
	_ = json.Unmarshal([]byte(ann), &st.Announcers)
	if st.Announcers == nil {
		st.Announcers = []int64{}
	}
	return st
}

func (s *Server) saveReleaseSettings(ctx context.Context, teamID int64, st releaseSettings) error {
	ann, _ := json.Marshal(st.Announcers)
	if st.SkipLabels == nil {
		st.SkipLabels = []int64{}
	}
	skip, _ := json.Marshal(st.SkipLabels)
	if st.Testers == nil {
		st.Testers = []int64{}
	}
	if st.FlagEnvs == nil {
		st.FlagEnvs = []flagEnv{}
	}
	if st.TestDays < 1 {
		st.TestDays = 7
	}
	if st.PageApprovers == nil {
		st.PageApprovers = []int64{}
	}
	approvers, _ := json.Marshal(st.PageApprovers)
	testers, _ := json.Marshal(st.Testers)
	envs, _ := json.Marshal(st.FlagEnvs)
	_, err := s.store.DB.ExecContext(ctx, `INSERT INTO team_releases (team_id, enabled, repo, slack_channel_id, announcers, since, branch, skip_labels, testers, test_days, flag_envs, auto_tested, test_email, page_file, page_approvers, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(team_id) DO UPDATE SET enabled=excluded.enabled, repo=excluded.repo, slack_channel_id=excluded.slack_channel_id,
		announcers=excluded.announcers, since=excluded.since, branch=excluded.branch, skip_labels=excluded.skip_labels,
		testers=excluded.testers, test_days=excluded.test_days, flag_envs=excluded.flag_envs,
		auto_tested=excluded.auto_tested, test_email=excluded.test_email,
		page_file=excluded.page_file, page_approvers=excluded.page_approvers, updated_at=excluded.updated_at`,
		teamID, st.Enabled, st.Repo, ptrArgI(st.SlackChannelID), string(ann), st.Since, st.Branch, string(skip), string(testers), st.TestDays, string(envs), st.AutoTested, st.TestEmail, st.PageFile, string(approvers), store.Now())
	return err
}

func ptrArgI(v *int64) any {
	if v == nil {
		return nil
	}
	return *v
}

// releasesOn reports whether the team tracks releases (shown on the team as releases_on).
func (s *Server) releasesOn(ctx context.Context, teamID int64) bool {
	var on bool
	_ = s.store.DB.QueryRowContext(ctx, `SELECT enabled FROM team_releases WHERE team_id = ?`, teamID).Scan(&on)
	return on
}

// canTell: the team's announcers, or its admins when it has none.
func canTell(st releaseSettings, a *access, teamID int64) bool {
	if len(st.Announcers) == 0 {
		return a.teams[teamID] == "admin"
	}
	for _, id := range st.Announcers {
		if id == a.uid {
			return true
		}
	}
	return false
}

// canUserTest: the team's user testers.
func canUserTest(st releaseSettings, a *access) bool {
	for _, id := range st.Testers {
		if id == a.uid {
			return true
		}
	}
	return false
}

func (s *Server) handleReleaseSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, err := s.loadTeam(r, s.accessOf(r), chi.URLParam(r, "ref"), needRead)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	st := s.releaseSettingsOf(ctx, t.ID)
	channels := []slackEntry{}
	if entries, _, err := s.slackEntries(ctx, t.ID); err == nil {
		for _, e := range entries {
			if e.Kind == "channel" {
				channels = append(channels, e)
			}
		}
	}
	var check *releaseCheck
	if v, ok := releaseChecks.Load(t.ID); ok {
		c := v.(releaseCheck)
		check = &c
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": st, "slack_channels": channels,
		"has_github_token": s.store.TeamGitHubToken(ctx, t.ID) != "", "email_ready": s.mailer.Ready(), "repos": s.teamRepos(ctx, t.ID), "last_check": check})
}

// teamRepos lists the GitHub repositories the team's pull requests come from (newest first).
func (s *Server) teamRepos(ctx context.Context, teamID int64) []string {
	rows, err := s.store.DB.QueryContext(ctx, `SELECT a.url FROM attachments a JOIN issues i ON i.id = a.issue_id
		WHERE i.team_id = ? AND a.kind = 'pull_request' AND a.url LIKE 'https://github.com/%' ORDER BY a.id DESC LIMIT 400`, teamID)
	if err != nil {
		return []string{}
	}
	defer rows.Close()
	seen, out := map[string]bool{}, []string{}
	for rows.Next() {
		var u string
		if rows.Scan(&u) != nil {
			continue
		}
		if ref, ok := parsePRURL(u); ok && !seen[strings.ToLower(ref.fullName())] {
			seen[strings.ToLower(ref.fullName())] = true
			out = append(out, ref.fullName())
		}
	}
	return out
}

var (
	repoNameRe   = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	branchNameRe = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)
)

func (s *Server) handlePutReleaseSettings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, err := s.loadTeam(r, s.accessOf(r), chi.URLParam(r, "ref"), needAdmin)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	var in struct {
		Enabled        *bool      `json:"enabled"`
		Repo           *string    `json:"repo"`
		SlackChannelID *int64     `json:"slack_channel_id"` // 0 = none
		Announcers     *[]int64   `json:"announcers"`
		Branch         *string    `json:"branch"`
		SkipLabels     *[]int64   `json:"skip_labels"`
		Testers        *[]int64   `json:"testers"`
		TestDays       *int       `json:"test_days"`
		FlagEnvs       *[]flagEnv `json:"flag_envs"`
		AutoTested     *bool      `json:"auto_tested"`
		TestEmail      *bool      `json:"test_email"`
		PageFile       *string    `json:"page_file"`
		PageApprovers  *[]int64   `json:"page_approvers"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	st := s.releaseSettingsOf(ctx, t.ID)
	if in.Enabled != nil {
		st.Enabled = *in.Enabled
		if st.Enabled && st.Since == "" {
			st.Since = store.Now()
		}
	}
	if in.Repo != nil {
		repo := strings.Trim(strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(*in.Repo, "https://"), "github.com/")), "/")
		if repo != "" && !repoNameRe.MatchString(repo) {
			writeErr(w, http.StatusBadRequest, "write the repository as owner/name, e.g. athenastudioAI/athena")
			return
		}
		st.Repo = repo
	}
	if in.SlackChannelID != nil {
		if *in.SlackChannelID == 0 {
			st.SlackChannelID = nil
		} else {
			_, secret, err := s.slackEntries(ctx, t.ID)
			if err != nil || secret[*in.SlackChannelID] == "" {
				writeErr(w, http.StatusBadRequest, "choose one of the team's Slack channels (Team settings → Integrations)")
				return
			}
			st.SlackChannelID = in.SlackChannelID
		}
	}
	if in.Announcers != nil {
		members := map[int64]bool{}
		for _, id := range s.store.TeamMemberIDs(ctx, t.ID) {
			members[id] = true
		}
		st.Announcers = []int64{}
		for _, id := range *in.Announcers {
			if !members[id] {
				writeErr(w, http.StatusBadRequest, "announcers must be members of the team")
				return
			}
			st.Announcers = append(st.Announcers, id)
		}
	}
	if in.Branch != nil {
		b := strings.TrimSpace(*in.Branch)
		if b != "" && !branchNameRe.MatchString(b) {
			writeErr(w, http.StatusBadRequest, "that is not a branch name")
			return
		}
		st.Branch = b
	}
	if in.SkipLabels != nil {
		labels, _ := s.store.TeamLabels(ctx, t.ID)
		ok := map[int64]bool{}
		for _, l := range labels {
			ok[l.ID] = true
		}
		st.SkipLabels = []int64{}
		for _, id := range *in.SkipLabels {
			if !ok[id] {
				writeErr(w, http.StatusBadRequest, "choose labels of the team")
				return
			}
			st.SkipLabels = append(st.SkipLabels, id)
		}
	}
	if in.Testers != nil {
		members := map[int64]bool{}
		for _, id := range s.store.TeamMemberIDs(ctx, t.ID) {
			members[id] = true
		}
		st.Testers = []int64{}
		for _, id := range *in.Testers {
			if !members[id] {
				writeErr(w, http.StatusBadRequest, "user testers must be members of the team")
				return
			}
			st.Testers = append(st.Testers, id)
		}
	}
	if in.TestDays != nil {
		if *in.TestDays < 1 || *in.TestDays > 60 {
			writeErr(w, http.StatusBadRequest, "testing days are 1 to 60")
			return
		}
		st.TestDays = *in.TestDays
	}
	if in.AutoTested != nil {
		st.AutoTested = *in.AutoTested
	}
	if in.TestEmail != nil {
		st.TestEmail = *in.TestEmail
	}
	if in.PageFile != nil {
		f, err := cleanPageFile(*in.PageFile)
		if err != nil {
			s.fail(w, err, "release settings")
			return
		}
		st.PageFile = f
	}
	if in.PageApprovers != nil {
		members := map[int64]bool{}
		for _, id := range s.store.TeamMemberIDs(ctx, t.ID) {
			members[id] = true
		}
		st.PageApprovers = []int64{}
		for _, id := range *in.PageApprovers {
			if !members[id] {
				writeErr(w, http.StatusBadRequest, "page approvers must be members of the team")
				return
			}
			st.PageApprovers = append(st.PageApprovers, id)
		}
	}
	envsChanged := false
	if in.FlagEnvs != nil {
		envs, err := cleanFlagEnvs(*in.FlagEnvs)
		if err != nil {
			s.fail(w, err, "release settings")
			return
		}
		st.FlagEnvs, envsChanged = envs, true
	}
	if err := s.saveReleaseSettings(ctx, t.ID, st); err != nil {
		s.fail(w, err, "release settings")
		return
	}
	if envsChanged {
		s.dropStaleFlagEnvs(ctx, t.ID, st.FlagEnvs)
		if releaseAsync {
			go s.readFlags(context.Background(), t)
		}
	}
	pendingCache.Delete(t.ID)
	s.send(ctx, change{Kind: "team", TeamIDs: []int64{t.ID}, IDs: []int64{t.ID}})
	writeJSON(w, http.StatusOK, map[string]any{"settings": st})
}

// ---------- clients ----------

type teamClient struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	Issues int    `json:"issues"`
}

func (s *Server) teamClients(ctx context.Context, teamID int64) ([]teamClient, error) {
	rows, err := s.store.DB.QueryContext(ctx, `SELECT c.id, c.name, (SELECT COUNT(1) FROM issue_ship sh WHERE sh.client_id = c.id)
		FROM team_clients c WHERE c.team_id = ? ORDER BY c.name`, teamID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []teamClient{}
	for rows.Next() {
		var c teamClient
		if err := rows.Scan(&c.ID, &c.Name, &c.Issues); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Server) handleClients(w http.ResponseWriter, r *http.Request) {
	t, err := s.loadTeam(r, s.accessOf(r), chi.URLParam(r, "ref"), needRead)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	out, err := s.teamClients(r.Context(), t.ID)
	if err != nil {
		s.fail(w, err, "clients")
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func clientName(v string) (string, error) {
	n := strings.Join(strings.Fields(v), " ")
	if n == "" || len(n) > 80 {
		return "", badRequest("write the client's name (up to 80 characters)")
	}
	return n, nil
}

func (s *Server) handleAddClient(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, err := s.loadTeam(r, s.accessOf(r), chi.URLParam(r, "ref"), needWrite)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	name, err := clientName(in.Name)
	if err != nil {
		s.fail(w, err, "client")
		return
	}
	var c teamClient
	err = s.store.DB.QueryRowContext(ctx, `SELECT id, name FROM team_clients WHERE team_id = ? AND name = ?`, t.ID, name).Scan(&c.ID, &c.Name)
	if err != nil {
		res, err := s.store.DB.ExecContext(ctx, `INSERT INTO team_clients (team_id, name, created_at) VALUES (?,?,?)`, t.ID, name, store.Now())
		if err != nil {
			s.fail(w, err, "client")
			return
		}
		c.ID, _ = res.LastInsertId()
		c.Name = name
	}
	s.send(ctx, change{Kind: "team", TeamIDs: []int64{t.ID}, IDs: []int64{t.ID}})
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleRenameClient(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, err := s.loadTeam(r, s.accessOf(r), chi.URLParam(r, "ref"), needAdmin)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	name, err := clientName(in.Name)
	if err != nil {
		s.fail(w, err, "client")
		return
	}
	res, err := s.store.DB.ExecContext(ctx, `UPDATE team_clients SET name = ? WHERE id = ? AND team_id = ?`, name, idParam(r, "id"), t.ID)
	if err != nil {
		writeErr(w, http.StatusConflict, "another client already has that name")
		return
	}
	if n, _ := res.RowsAffected(); n == 0 {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	s.send(ctx, change{Kind: "team", TeamIDs: []int64{t.ID}, IDs: []int64{t.ID}})
	writeJSON(w, http.StatusOK, teamClient{ID: idParam(r, "id"), Name: name})
}

func (s *Server) handleDeleteClient(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, err := s.loadTeam(r, s.accessOf(r), chi.URLParam(r, "ref"), needAdmin)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	if _, err := s.store.DB.ExecContext(ctx, `DELETE FROM team_clients WHERE id = ? AND team_id = ?`, idParam(r, "id"), t.ID); err != nil {
		s.fail(w, err, "client")
		return
	}
	s.send(ctx, change{Kind: "team", TeamIDs: []int64{t.ID}, IDs: []int64{t.ID}})
	w.WriteHeader(http.StatusNoContent)
}

// ---------- one issue ----------

// shipRow is one issue of the team with its way out (own values and, for an
// issue with sub-issues, what they add up to).
type shipRow struct {
	ID            int64   `json:"id"`
	Identifier    string  `json:"identifier"`
	Title         string  `json:"title"`
	StateID       int64   `json:"state_id"`
	StateType     string  `json:"state_type"`
	StateName     string  `json:"state_name"`
	ParentID      *int64  `json:"parent_id"`
	AssigneeID    *int64  `json:"assignee_id"`
	ProjectID     *int64  `json:"project_id"`
	ProjectName   string  `json:"project_name"`
	CompletedAt   *string `json:"completed_at"`
	Requested     string  `json:"requested"` // "" | client | internal
	ClientID      *int64  `json:"client_id"`
	ClientName    string  `json:"client_name"`
	RequestedUser string  `json:"requested_user"`
	EpicID        *int64  `json:"epic_id"`
	EpicIdent     string  `json:"epic_identifier"`
	EpicTitle     string  `json:"epic_title"`
	TestedAt      *string `json:"tested_at"`
	TestedBy      *int64  `json:"tested_by"`
	TestedFrom    string  `json:"tested_from,omitempty"` // "sub-issues" when they all are
	// User tested (teams with user testers): the second tick, after the engineer's.
	UserTestedAt   *string `json:"user_tested_at"`
	UserTestedBy   *int64  `json:"user_tested_by"`
	UserTestedFrom string  `json:"user_tested_from,omitempty"`
	SubUserTested  int     `json:"sub_user_tested"`
	// Handed over to the user testers (itself, or its epic: HandedFrom "epic").
	HandedOverAt *string `json:"handed_over_at"`
	HandedOverBy *int64  `json:"handed_over_by"`
	HandedFrom   string  `json:"handed_from,omitempty"`
	TestedCI     string  `json:"tested_ci,omitempty"` // "checks": Engineer tested ticked by its passing checks
	// The feature flag it sits behind and that flag's state.
	FlagMode     string     `json:"flag_mode"` // '' found by itself | set | none
	Flag         string     `json:"flag"`      // the flag in effect ('' = none known)
	FlagFrom     string     `json:"flag_from"` // set | none | pr-said | pr-none | pr | sub-issues | issue | epic
	FlagState    *flagState `json:"flag_state"`
	FlagFound    string     `json:"flag_found,omitempty"` // the flag its pull requests (or its sub-issues') point to
	ReleaseID    *int64     `json:"release_id"`
	Version      string     `json:"version"`
	ReleasedAt   *string    `json:"released_at"`
	ReleasedFrom string     `json:"released_from,omitempty"` // "sub-issues" when they all are
	ToldAt       *string    `json:"told_at"`
	ToldBy       *int64     `json:"told_by"`
	SubTotal     int        `json:"sub_total"`
	SubTested    int        `json:"sub_tested"`
	SubReleased  int        `json:"sub_released"`
	SubOpen      []subPart  `json:"sub_open,omitempty"` // its sub-issues that aren't done yet: nothing to test there
	NoRelease    bool       `json:"no_release"`         // needs no release (ticked, or a label the team skips)
	NoReleaseWhy string     `json:"no_release_why"`     // "" | ticked | label
	PRs          int        `json:"prs"`                // pull requests linked (its own and its sub-issues')
	Next         bool       `json:"next"`               // merged on the development branch, not on production yet
	MoreSince    string     `json:"more_since"`         // live in this version already, with more work merged since (Next)
	// Its newest finished UI test (ui_tests.go); shown, never a tick: nothing is signed off by it.
	UITest *uiTestBrief `json:"ui_test,omitempty"`
	// Where its "How to test" stands (test_steps.go): ready | writing | failed, "" = none.
	TestSteps string `json:"test_steps,omitempty"`

	// NoUserTest: it (or its epic) goes without user testing (ATH-975):
	// the engineer's test is enough, nothing waits for the user testers.
	NoUserTest bool `json:"no_user_test,omitempty"`

	isEpic   bool
	ownRel   *int64
	ownTest  *string
	ownUser  *string
	ownFlag  string // the flag set by hand ('' = none set)
	reminded bool
	// its flag was found in its sub-issues' pull requests
	foundFromSubs bool
	// what its pull requests' descriptions say: a flag, "-" (none) or ""
	flagSaid string
}

func (r *shipRow) tested() bool     { return r.TestedAt != nil }
func (r *shipRow) userTested() bool { return r.UserTestedAt != nil }
func (r *shipRow) released() bool   { return r.ReleaseID != nil }

// testsDone: tested by the engineer and, when the team tests with users, by a user tester.
func (r *shipRow) testsDone(st releaseSettings) bool {
	return r.tested() && (!st.userTesting() || r.NoUserTest || r.userTested())
}

// noUserTestSQL: the row's issue (i, its epic e) goes without user testing:
// it is such an epic, or in one, or a sub-issue of an issue in one.
const noUserTestSQL = `EXISTS (SELECT 1 FROM epic_plans np WHERE np.no_user_testing = 1 AND np.issue_id IN (i.id, COALESCE(e.id, 0),
		COALESCE((SELECT pi.epic_id FROM issues pi WHERE pi.id = i.parent_id), 0)))`

// skipsUserTest: the issue goes without user testing (see noUserTestSQL).
func (s *Server) skipsUserTest(ctx context.Context, issueID int64) bool {
	var on bool
	_ = s.store.DB.QueryRowContext(ctx, `SELECT `+noUserTestSQL+` FROM issues i
		LEFT JOIN issues e ON e.id = i.epic_id AND e.team_id = i.team_id AND e.is_epic = 1 AND e.deleted_at IS NULL WHERE i.id = ?`, issueID).Scan(&on)
	return on
}

// flagOff: its flag is off in every production environment (users can't see it).
func (r *shipRow) flagOff() bool { return r.FlagState != nil && r.FlagState.Prod == "off" }

type releaseInfo struct {
	ID            int64   `json:"id"`
	Repo          string  `json:"repo"`
	Version       string  `json:"version"`
	URL           string  `json:"url"`
	PublishedAt   string  `json:"published_at"`
	Imported      bool    `json:"imported"`
	Note          string  `json:"note"`
	SlackPostedAt *string `json:"slack_posted_at"`
	SlackError    string  `json:"slack_error"`
	// Filled for the view.
	IssueIDs []int64 `json:"issue_ids"`
	Told     int     `json:"told"`
	Parts    int     `json:"parts"`    // sub-issues in it whose issue is not live yet
	Unlinked int     `json:"unlinked"` // its pull requests that belong to no issue (not ignored)
	ToldAt   *string `json:"told_at"`
}

func (s *Server) teamReleases(ctx context.Context, teamID int64, limit int) ([]releaseInfo, error) {
	rows, err := s.store.DB.QueryContext(ctx, `SELECT id, repo, version, url, published_at, imported, note, slack_posted_at, slack_error
		FROM releases WHERE team_id = ? ORDER BY published_at DESC, id DESC LIMIT ?`, teamID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []releaseInfo{}
	for rows.Next() {
		var x releaseInfo
		var posted sql.NullString
		if err := rows.Scan(&x.ID, &x.Repo, &x.Version, &x.URL, &x.PublishedAt, &x.Imported, &x.Note, &posted, &x.SlackError); err != nil {
			return nil, err
		}
		if posted.Valid {
			x.SlackPostedAt = &posted.String
		}
		x.IssueIDs = []int64{}
		out = append(out, x)
	}
	return out, rows.Err()
}

// subPart: a sub-issue that isn't done yet, shown as what its parent waits for.
type subPart struct {
	Identifier string `json:"identifier"`
	Title      string `json:"title"`
	StateName  string `json:"state_name"`
}

// shipRows loads the team's live, not canceled issues that are done, tested
// or released (with their sub-issues), and works out the roll-up: an issue
// with sub-issues is tested / released once all its not canceled sub-issues are.
// only > 0 loads that issue (and its sub-issues) only.
func (s *Server) shipRows(ctx context.Context, teamID, only int64) (map[int64]*shipRow, error) {
	skip, _ := json.Marshal(s.releaseSettingsOf(ctx, teamID).SkipLabels)
	rows, err := s.store.DB.QueryContext(ctx, `SELECT COALESCE(sh.no_release, 0),
		EXISTS (SELECT 1 FROM issue_labels il WHERE il.issue_id = i.id AND il.label_id IN (SELECT value FROM json_each(?))),
		(SELECT COUNT(1) FROM attachments a WHERE a.issue_id = i.id AND a.kind = 'pull_request'), i.id, `+store.PrefixSQL("i", "t")+`, i.number, i.title, i.state_id, ws.type, ws.name, i.parent_id, i.assignee_id, i.project_id,
		COALESCE(p.name, ''), i.completed_at, i.is_epic,
		COALESCE(sh.requested, ''), sh.client_id, COALESCE(c.name, ''), COALESCE(sh.requested_user, ''),
		sh.tested_at, sh.tested_by, sh.release_id, COALESCE(rl.version, ''), rl.published_at, sh.told_at, sh.told_by,
		sh.user_tested_at, sh.user_tested_by, sh.test_reminded_at IS NOT NULL, COALESCE(sh.flag_mode, ''), COALESCE(sh.flag, ''),
		e.id, CASE WHEN e.id IS NULL THEN '' ELSE `+store.IdentSQL("e", "t")+` END, COALESCE(e.title, ''),
		sh.handed_over_at, sh.handed_over_by, COALESCE(sh.tested_ci, ''),
		(SELECT eh.handed_over_at FROM issue_ship eh WHERE eh.issue_id = e.id), (SELECT eh.handed_over_by FROM issue_ship eh WHERE eh.issue_id = e.id),
		`+noUserTestSQL+`
		FROM issues i JOIN teams t ON t.id = i.team_id JOIN workflow_states ws ON ws.id = i.state_id
		LEFT JOIN issues e ON e.id = i.epic_id AND e.team_id = i.team_id AND e.is_epic = 1 AND e.deleted_at IS NULL
		LEFT JOIN projects p ON p.id = i.project_id
		LEFT JOIN issue_ship sh ON sh.issue_id = i.id
		LEFT JOIN team_clients c ON c.id = sh.client_id
		LEFT JOIN releases rl ON rl.id = sh.release_id
		WHERE i.team_id = ? AND i.deleted_at IS NULL AND ws.type != 'canceled'
		  AND (? = 0 OR i.id = ? OR i.parent_id = ?)
		  AND (i.id = ? OR ws.type = 'completed' OR sh.issue_id IS NOT NULL OR i.parent_id IS NOT NULL
		       OR EXISTS (SELECT 1 FROM issues c2 WHERE c2.parent_id = i.id AND c2.deleted_at IS NULL))`, string(skip), teamID, only, only, only, only)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]*shipRow{}
	for rows.Next() {
		x := &shipRow{}
		var key string
		var num int64
		var parent, assignee, project, client, testedBy, rel, toldBy, userBy, epic, handBy, epicHandBy sql.NullInt64
		var completed, tested, relAt, told, userAt, handAt, epicHandAt sql.NullString
		var ticked, labeled bool
		if err := rows.Scan(&ticked, &labeled, &x.PRs, &x.ID, &key, &num, &x.Title, &x.StateID, &x.StateType, &x.StateName, &parent, &assignee, &project, &x.ProjectName, &completed, &x.isEpic,
			&x.Requested, &client, &x.ClientName, &x.RequestedUser, &tested, &testedBy, &rel, &x.Version, &relAt, &told, &toldBy,
			&userAt, &userBy, &x.reminded, &x.FlagMode, &x.ownFlag, &epic, &x.EpicIdent, &x.EpicTitle,
			&handAt, &handBy, &x.TestedCI, &epicHandAt, &epicHandBy, &x.NoUserTest); err != nil {
			return nil, err
		}
		x.HandedOverAt, x.HandedOverBy = nullS(handAt), nullP(handBy)
		if x.HandedOverAt == nil && epicHandAt.Valid {
			x.HandedOverAt, x.HandedOverBy, x.HandedFrom = nullS(epicHandAt), nullP(epicHandBy), "epic"
		}
		x.UserTestedAt, x.UserTestedBy, x.EpicID = nullS(userAt), nullP(userBy), nullP(epic)
		x.ownUser = x.UserTestedAt
		if x.FlagMode != "set" {
			x.ownFlag = ""
		}
		x.Identifier = key + "-" + strconv.FormatInt(num, 10)
		x.ParentID, x.AssigneeID, x.ProjectID, x.ClientID = nullP(parent), nullP(assignee), nullP(project), nullP(client)
		x.CompletedAt, x.TestedAt, x.ReleasedAt, x.ToldAt = nullS(completed), nullS(tested), nullS(relAt), nullS(told)
		x.TestedBy, x.ReleaseID, x.ToldBy = nullP(testedBy), nullP(rel), nullP(toldBy)
		x.ownRel, x.ownTest = x.ReleaseID, x.TestedAt
		switch {
		case ticked:
			x.NoRelease, x.NoReleaseWhy = true, "ticked"
		case labeled:
			x.NoRelease, x.NoReleaseWhy = true, "label"
		}
		out[x.ID] = x
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// roll the sub-issues up into their issue
	type agg struct {
		total, tested, released, user int
		lastTest, lastRelAt, lastUser string
		lastRel                       *shipRow
		open                          []subPart
	}
	sums := map[int64]*agg{}
	for _, x := range out {
		if x.ParentID == nil {
			continue
		}
		if p := out[*x.ParentID]; p != nil {
			p.PRs += x.PRs
		}
		if x.NoRelease && x.ReleaseID == nil { // non-code work under the issue: not waited for
			continue
		}
		a := sums[*x.ParentID]
		if a == nil {
			a = &agg{}
			sums[*x.ParentID] = a
		}
		a.total++
		if x.StateType != "completed" {
			a.open = append(a.open, subPart{Identifier: x.Identifier, Title: x.Title, StateName: x.StateName})
		}
		if x.TestedAt != nil {
			a.tested++
			if *x.TestedAt > a.lastTest {
				a.lastTest = *x.TestedAt
			}
		}
		if x.UserTestedAt != nil {
			a.user++
			if *x.UserTestedAt > a.lastUser {
				a.lastUser = *x.UserTestedAt
			}
		}
		if x.ReleaseID != nil {
			a.released++
			if x.ReleasedAt != nil && *x.ReleasedAt >= a.lastRelAt {
				a.lastRelAt, a.lastRel = *x.ReleasedAt, x
			}
		}
	}
	for id, a := range sums {
		p := out[id]
		if p == nil || a.total == 0 {
			continue
		}
		p.SubTotal, p.SubTested, p.SubReleased, p.SubUserTested = a.total, a.tested, a.released, a.user
		sort.Slice(a.open, func(i, j int) bool { return a.open[i].Identifier < a.open[j].Identifier })
		p.SubOpen = a.open
		if p.TestedAt == nil && a.tested == a.total {
			t := a.lastTest
			p.TestedAt, p.TestedFrom = &t, "sub-issues"
		}
		if p.UserTestedAt == nil && a.user == a.total {
			t := a.lastUser
			p.UserTestedAt, p.UserTestedFrom = &t, "sub-issues"
		}
		if p.ReleaseID == nil && a.released == a.total && a.lastRel != nil {
			p.ReleaseID, p.Version, p.ReleasedAt, p.ReleasedFrom = a.lastRel.ReleaseID, a.lastRel.Version, a.lastRel.ReleasedAt, "sub-issues"
		}
	}
	s.fillFlags(ctx, teamID, out)
	s.fillUITests(ctx, out)
	s.fillTestSteps(ctx, out)
	return out, nil
}

func nullP(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	n := v.Int64
	return &n
}

func nullS(v sql.NullString) *string {
	if !v.Valid {
		return nil
	}
	s := v.String
	return &s
}

func (s *Server) handleIssueRelease(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := s.accessOf(r)
	is, err := s.loadIssue(r, a, chi.URLParam(r, "ref"), needRead)
	if err != nil {
		s.fail(w, err, "issue")
		return
	}
	writeJSON(w, http.StatusOK, s.issueReleaseOut(ctx, a, is))
}

func (s *Server) issueReleaseOut(ctx context.Context, a *access, is *store.Issue) map[string]any {
	st := s.releaseSettingsOf(ctx, is.TeamID)
	clients, _ := s.teamClients(ctx, is.TeamID)
	out := map[string]any{"enabled": st.Enabled, "can_tell": canTell(st, a, is.TeamID), "can_test": a.can(is.TeamID, needWrite), "clients": clients,
		"user_testing": st.userTesting(), "can_user_test": canUserTest(st, a), "test_days": st.TestDays, "flags_on": len(st.FlagEnvs) > 0}
	rows, _ := s.shipRows(ctx, is.TeamID, is.ID)
	row := rows[is.ID]
	if row == nil { // canceled: nothing to ship, but who asked still shows
		row = &shipRow{ID: is.ID, Identifier: is.Identifier}
		var client sql.NullInt64
		_ = s.store.DB.QueryRowContext(ctx, `SELECT sh.requested, sh.client_id, COALESCE(c.name, ''), sh.requested_user FROM issue_ship sh
			LEFT JOIN team_clients c ON c.id = sh.client_id WHERE sh.issue_id = ?`, is.ID).Scan(&row.Requested, &client, &row.ClientName, &row.RequestedUser)
		row.ClientID = nullP(client)
	}
	if st.Enabled && row.StateType != "" {
		if t, err := s.store.GetTeam(ctx, is.TeamID); err == nil && t != nil {
			if p := s.pendingOf(ctx, t, false); p != nil {
				_, ids := s.pendingMatched(ctx, t, p)
				var mine []int64 // the issue itself or one of its sub-issues
				for _, id := range ids {
					if rows[id] != nil {
						mine = append(mine, id)
					}
				}
				s.markNext(ctx, is.TeamID, rows, mine)
			}
		}
	}
	out["ship"] = row
	if len(st.FlagEnvs) > 0 {
		out["flags"] = s.flagNames(ctx, is.TeamID)
	}
	if t := s.testInfo(st, row); t != nil {
		out["test"] = t
	}
	if row.ReleaseID != nil {
		var u string
		_ = s.store.DB.QueryRowContext(ctx, `SELECT url FROM releases WHERE id = ?`, *row.ReleaseID).Scan(&u)
		out["release_url"] = u
	}
	return out
}

func (s *Server) handlePutIssueRelease(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := s.accessOf(r)
	is, err := s.loadIssue(r, a, chi.URLParam(r, "ref"), needWrite)
	if err != nil {
		s.fail(w, err, "issue")
		return
	}
	var in struct {
		Tested        *bool   `json:"tested"`
		Told          *bool   `json:"told"`
		Requested     *string `json:"requested"` // "" | client | internal
		ClientID      *int64  `json:"client_id"` // 0 = none
		RequestedUser *string `json:"requested_user"`
		NoRelease     *bool   `json:"no_release"`
		UserTested    *bool   `json:"user_tested"`
		FlagMode      *string `json:"flag_mode"` // '' found by itself | set | none
		Flag          *string `json:"flag"`
		HandedOver    *bool   `json:"handed_over"` // to the user testers (an epic: all its issues)
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	st := s.releaseSettingsOf(ctx, is.TeamID)
	uid := a.uid
	if _, err := s.store.DB.ExecContext(ctx, `INSERT OR IGNORE INTO issue_ship (issue_id, updated_at) VALUES (?, ?)`, is.ID, store.Now()); err != nil {
		s.fail(w, err, "release")
		return
	}
	hist := func(field, to, label string) {
		_ = s.store.AddHistory(ctx, store.History{IssueID: &is.ID, ActorID: &uid, Field: field, ToValue: to, ToLabel: label})
	}
	if in.Requested != nil || in.ClientID != nil || in.RequestedUser != nil {
		var cur struct {
			req, user string
			client    sql.NullInt64
		}
		_ = s.store.DB.QueryRowContext(ctx, `SELECT requested, client_id, requested_user FROM issue_ship WHERE issue_id = ?`, is.ID).Scan(&cur.req, &cur.client, &cur.user)
		req, user := cur.req, cur.user
		client := nullP(cur.client)
		if in.Requested != nil {
			req = *in.Requested
			if req != "" && req != "client" && req != "internal" {
				writeErr(w, http.StatusBadRequest, "requested is client, internal or empty")
				return
			}
		}
		if in.ClientID != nil {
			if *in.ClientID == 0 {
				client = nil
			} else {
				var ok int
				_ = s.store.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM team_clients WHERE id = ? AND team_id = ?`, *in.ClientID, is.TeamID).Scan(&ok)
				if ok == 0 {
					writeErr(w, http.StatusBadRequest, "that client is not one of the team's")
					return
				}
				client = in.ClientID
				if in.Requested == nil {
					req = "client"
				}
			}
		}
		if in.RequestedUser != nil {
			user = strings.Join(strings.Fields(*in.RequestedUser), " ")
			if len(user) > 120 {
				writeErr(w, http.StatusBadRequest, "keep the user's name under 120 characters")
				return
			}
		}
		if req != "client" {
			client = nil
		}
		if req == "" {
			user = ""
		}
		if _, err := s.store.DB.ExecContext(ctx, `UPDATE issue_ship SET requested = ?, client_id = ?, requested_user = ?, updated_at = ? WHERE issue_id = ?`,
			req, ptrArgI(client), user, store.Now(), is.ID); err != nil {
			s.fail(w, err, "release")
			return
		}
		label := "Internal"
		switch req {
		case "client":
			var name string
			if client != nil {
				_ = s.store.DB.QueryRowContext(ctx, `SELECT name FROM team_clients WHERE id = ?`, *client).Scan(&name)
			}
			label = strings.TrimSpace(firstNonEmpty(name, "Client") + " " + user)
		case "":
			label = ""
		}
		if req != cur.req || ptrArgI(client) != ptrArgI(nullP(cur.client)) || user != cur.user {
			hist("requested_by", req, label)
		}
	}
	if in.Tested != nil {
		if *in.Tested {
			res, err := s.store.DB.ExecContext(ctx, `UPDATE issue_ship SET tested_at = ?, tested_by = ?, updated_at = ? WHERE issue_id = ? AND tested_at IS NULL`, store.Now(), uid, store.Now(), is.ID)
			if err != nil {
				s.fail(w, err, "release")
				return
			}
			if n, _ := res.RowsAffected(); n > 0 {
				hist("tested", "1", "")
			}
		} else {
			var told sql.NullString
			_ = s.store.DB.QueryRowContext(ctx, `SELECT told_at FROM issue_ship WHERE issue_id = ?`, is.ID).Scan(&told)
			if told.Valid {
				writeErr(w, http.StatusConflict, "users were already told about it: untick Users told first")
				return
			}
			res, _ := s.store.DB.ExecContext(ctx, `UPDATE issue_ship SET tested_at = NULL, tested_by = NULL, tested_ci = '', test_reminded_at = NULL, updated_at = ? WHERE issue_id = ? AND tested_at IS NOT NULL`, store.Now(), is.ID)
			if n, _ := res.RowsAffected(); n > 0 {
				hist("tested", "0", "")
			}
		}
	}
	if in.UserTested != nil {
		if !canUserTest(st, a) {
			writeErr(w, http.StatusForbidden, "only the team's user testers tick User tested (Team settings → Releases)")
			return
		}
		if *in.UserTested {
			res, err := s.store.DB.ExecContext(ctx, `UPDATE issue_ship SET user_tested_at = ?, user_tested_by = ?, updated_at = ? WHERE issue_id = ? AND user_tested_at IS NULL`, store.Now(), uid, store.Now(), is.ID)
			if err != nil {
				s.fail(w, err, "release")
				return
			}
			if n, _ := res.RowsAffected(); n > 0 {
				hist("user_tested", "1", "")
			}
		} else {
			var told sql.NullString
			_ = s.store.DB.QueryRowContext(ctx, `SELECT told_at FROM issue_ship WHERE issue_id = ?`, is.ID).Scan(&told)
			if told.Valid {
				writeErr(w, http.StatusConflict, "users were already told about it: untick Users told first")
				return
			}
			res, _ := s.store.DB.ExecContext(ctx, `UPDATE issue_ship SET user_tested_at = NULL, user_tested_by = NULL, updated_at = ? WHERE issue_id = ? AND user_tested_at IS NOT NULL`, store.Now(), is.ID)
			if n, _ := res.RowsAffected(); n > 0 {
				hist("user_tested", "0", "")
			}
		}
	}
	if in.HandedOver != nil {
		if !st.userTesting() {
			writeErr(w, http.StatusBadRequest, "the team has no user testers (Team settings → Releases)")
			return
		}
		if *in.HandedOver && s.skipsUserTest(ctx, is.ID) {
			writeErr(w, http.StatusBadRequest, is.Identifier+" goes without user testing (switched off on its epic's plan): there is nothing to hand over")
			return
		}
		if *in.HandedOver {
			res, err := s.store.DB.ExecContext(ctx, `UPDATE issue_ship SET handed_over_at = ?, handed_over_by = ?, updated_at = ? WHERE issue_id = ? AND handed_over_at IS NULL`, store.Now(), uid, store.Now(), is.ID)
			if err != nil {
				s.fail(w, err, "release")
				return
			}
			if n, _ := res.RowsAffected(); n > 0 {
				hist("handed_over", "1", "")
			}
		} else {
			res, _ := s.store.DB.ExecContext(ctx, `UPDATE issue_ship SET handed_over_at = NULL, handed_over_by = NULL,
				test_reminded_at = CASE WHEN tested_at IS NULL THEN NULL ELSE test_reminded_at END, updated_at = ? WHERE issue_id = ? AND handed_over_at IS NOT NULL`, store.Now(), is.ID)
			if n, _ := res.RowsAffected(); n > 0 {
				hist("handed_over", "0", "")
			}
		}
	}
	if in.FlagMode != nil {
		mode, flag := *in.FlagMode, ""
		switch mode {
		case "", "none":
		case "set":
			if in.Flag != nil {
				flag = strings.TrimSpace(*in.Flag)
			}
			if !flagNameRe.MatchString(flag) {
				writeErr(w, http.StatusBadRequest, "choose the flag (its name, like MEETINGS_ENABLED)")
				return
			}
		default:
			writeErr(w, http.StatusBadRequest, "flag_mode is set, none or empty")
			return
		}
		res, _ := s.store.DB.ExecContext(ctx, `UPDATE issue_ship SET flag_mode = ?, flag = ?, updated_at = ? WHERE issue_id = ? AND (flag_mode != ? OR flag != ?)`, mode, flag, store.Now(), is.ID, mode, flag)
		if n, _ := res.RowsAffected(); n > 0 {
			hist("feature_flag", mode, flag)
		}
	}
	if in.NoRelease != nil {
		res, _ := s.store.DB.ExecContext(ctx, `UPDATE issue_ship SET no_release = ?, updated_at = ? WHERE issue_id = ? AND no_release != ?`, *in.NoRelease, store.Now(), is.ID, *in.NoRelease)
		if n, _ := res.RowsAffected(); n > 0 {
			v := "0"
			if *in.NoRelease {
				v = "1"
			}
			hist("no_release", v, "")
		}
	}
	if in.Told != nil {
		if !canTell(st, a, is.TeamID) {
			writeErr(w, http.StatusForbidden, "only the team's announcers tick Users told (Team settings → Releases)")
			return
		}
		if *in.Told {
			rows, err := s.shipRows(ctx, is.TeamID, is.ID)
			if err != nil {
				s.fail(w, err, "release")
				return
			}
			row := rows[is.ID]
			if row == nil || !row.testsDone(st) || !row.released() {
				msg := "users can be told once it is both tested and live on production"
				if st.userTesting() {
					msg = "users can be told once it is tested by the engineer and by a user tester, and live on production"
				}
				writeErr(w, http.StatusConflict, msg)
				return
			}
			res, _ := s.store.DB.ExecContext(ctx, `UPDATE issue_ship SET told_at = ?, told_by = ?, updated_at = ? WHERE issue_id = ? AND told_at IS NULL`, store.Now(), uid, store.Now(), is.ID)
			if n, _ := res.RowsAffected(); n > 0 {
				hist("users_told", "1", "")
			}
		} else {
			res, _ := s.store.DB.ExecContext(ctx, `UPDATE issue_ship SET told_at = NULL, told_by = NULL, updated_at = ? WHERE issue_id = ? AND told_at IS NOT NULL`, store.Now(), is.ID)
			if n, _ := res.RowsAffected(); n > 0 {
				hist("users_told", "0", "")
			}
		}
	}
	ids := []int64{is.ID}
	if is.ParentID != nil {
		ids = append(ids, *is.ParentID) // its issue's roll-up changed too
	}
	if (in.FlagMode != nil || in.HandedOver != nil) && is.IsEpic { // its issues take its flag and its hand-over
		ids = append(ids, s.epicIssueIDs(ctx, is.ID)...)
	}
	s.send(ctx, change{Kind: "issue", TeamIDs: []int64{is.TeamID}, IDs: ids, ActorID: uid})
	writeJSON(w, http.StatusOK, s.issueReleaseOut(ctx, a, is))
}

// ---------- the Releases tab ----------

func (s *Server) handleReleasesView(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := s.accessOf(r)
	t, err := s.loadTeam(r, a, chi.URLParam(r, "ref"), needRead)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	st := s.releaseSettingsOf(ctx, t.ID)
	rows, err := s.shipRows(ctx, t.ID, 0)
	if err != nil {
		s.fail(w, err, "releases")
		return
	}
	rels, err := s.teamReleases(ctx, t.ID, 100)
	if err != nil {
		s.fail(w, err, "releases")
		return
	}
	clients, _ := s.teamClients(ctx, t.ID)
	// the next release: issues merged on the development branch, not live yet
	var pending map[string]any
	var pages *pageChanges
	if p := s.pendingOf(ctx, t, false); p != nil {
		if pages = s.pagesOf(ctx, t, p, 10*time.Minute); pages != nil {
			pages.CanOK = canOKPages(st, a, t.ID)
		}
		prs, ids := s.pendingMatched(ctx, t, p)
		s.markNext(ctx, t.ID, rows, ids)
		pending = map[string]any{"repo": p.Repo, "base": p.Base, "branch": p.Branch, "at": p.At, "error": p.Error, "prs": len(prs), "unlinked": unlinked(prs)}
	}
	counts := s.unlinkedCounts(ctx, t)
	ready, next, waiting, told, flagOff, toTest := []*shipRow{}, []*shipRow{}, []*shipRow{}, []*shipRow{}, []*shipRow{}, []*shipRow{}
	byRel := map[int64]*releaseInfo{}
	for i := range rels {
		byRel[rels[i].ID] = &rels[i]
		rels[i].Unlinked = counts[rels[i].ID]
	}
	for _, x := range rows {
		if x.ParentID != nil {
			// a sub-issue live before its issue: a part of the release
			if x.ownRel != nil {
				if p := rows[*x.ParentID]; p == nil || p.ReleaseID == nil || *p.ReleaseID != *x.ownRel {
					if rl := byRel[*x.ownRel]; rl != nil {
						rl.Parts++
					}
				}
			}
			continue
		}
		if x.isEpic {
			continue
		}
		if s.testInfo(st, x) != nil {
			toTest = append(toTest, x) // tested by the engineer, a user tester's turn
		}
		if x.ReleaseID != nil {
			if rl := byRel[*x.ReleaseID]; rl != nil {
				rl.IssueIDs = append(rl.IssueIDs, x.ID)
				if x.ToldAt != nil {
					rl.Told++
					if rl.ToldAt == nil || *x.ToldAt > *rl.ToldAt {
						rl.ToldAt = x.ToldAt
					}
				}
			}
		}
		switch {
		case x.Next: // more of it is on its way, even when a part is live or told already
			next = append(next, x)
		case x.ToldAt != nil:
			told = append(told, x)
		case x.testsDone(st) && x.released() && x.flagOff():
			flagOff = append(flagOff, x) // tested and live, but users can't see it yet
		case x.testsDone(st) && x.released():
			ready = append(ready, x)
		case x.released():
			waiting = append(waiting, x) // live, not tested yet
		case x.NoRelease:
		case x.StateType == "completed" && x.CompletedAt != nil && *x.CompletedAt >= st.Since:
			waiting = append(waiting, x) // done, not found on the way to production
		}
	}
	newest := func(list []*shipRow, at func(*shipRow) string) {
		sort.Slice(list, func(i, j int) bool {
			if a, b := at(list[i]), at(list[j]); a != b {
				return a > b
			}
			return list[i].ID > list[j].ID
		})
	}
	val := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	newest(ready, func(x *shipRow) string { return val(x.ReleasedAt) })
	newest(waiting, func(x *shipRow) string { return val(x.CompletedAt) })
	newest(next, func(x *shipRow) string { return val(x.CompletedAt) })
	newest(told, func(x *shipRow) string { return val(x.ToldAt) })
	newest(flagOff, func(x *shipRow) string { return val(x.ReleasedAt) })
	tests := map[int64]*testInfo{}
	for _, x := range toTest {
		tests[x.ID] = s.testInfo(st, x)
	}
	// to test: the longest waiting first
	sort.Slice(toTest, func(i, j int) bool {
		if a, b := tests[toTest[i].ID].Since, tests[toTest[j].ID].Since; a != b {
			return a < b
		}
		return toTest[i].ID < toTest[j].ID
	})
	testingEpics := epicsInUserTest(toTest)
	// the next push: how many of its issues are not tested yet (by the engineer or a user tester)
	untested, inUserTest := 0, 0
	for _, x := range next {
		if !x.testsDone(st) {
			untested++
		}
		if tests[x.ID] != nil {
			inUserTest++
		}
	}
	if len(told) > 300 {
		told = told[:300]
	}
	var channel string
	if st.SlackChannelID != nil {
		if entries, _, err := s.slackEntries(ctx, t.ID); err == nil {
			for _, e := range entries {
				if e.ID == *st.SlackChannelID {
					channel = e.Name
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"settings": st, "can_tell": canTell(st, a, t.ID), "can_test": a.can(t.ID, needWrite), "can_admin": a.can(t.ID, needAdmin),
		"can_user_test": canUserTest(st, a),
		"slack_channel": channel, "ready": ready, "next": next, "waiting": waiting, "told": told, "releases": rels, "clients": clients,
		"pending": pending, "flag_off": flagOff, "to_test": toTest, "tests": tests, "next_untested": untested, "next_in_user_test": inUserTest,
		"epics": s.teamEpicList(ctx, t.ID), "flags": s.flagsView(ctx, t.ID, st, rows), "testing_epics": testingEpics,
		"pages": pages, // the next release's page changes (null = not tracked)
		"steps": true,  // this instance has "How to test" (an older connected one does not: the page hides it)
	})
}

// markNext sets Next on the issues merged on the development branch (ids) and
// on their issue when they are sub-issues, loading the ones rows doesn't hold
// (not done yet). One already live in an earlier release keeps it and says
// MoreSince: what was merged after that release is not on production yet.
func (s *Server) markNext(ctx context.Context, teamID int64, rows map[int64]*shipRow, ids []int64) {
	load := func(id int64) *shipRow {
		if x := rows[id]; x != nil {
			return x
		}
		more, _ := s.shipRows(ctx, teamID, id) // not done yet: it and its sub-issues
		for k, v := range more {
			if rows[k] == nil {
				rows[k] = v
			}
		}
		return rows[id]
	}
	next := func(x *shipRow) {
		x.Next = true
		if x.ReleaseID != nil && x.MoreSince == "" {
			x.MoreSince = x.Version
		}
	}
	for _, id := range ids {
		x := load(id)
		if x == nil {
			continue
		}
		next(x)
		if x.ParentID != nil {
			if p := load(*x.ParentID); p != nil && !p.isEpic {
				next(p)
			}
		}
	}
}

// handleReleaseTold ticks Users told on every issue of the release that is tested.
func (s *Server) handleReleaseTold(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := s.accessOf(r)
	t, err := s.loadTeam(r, a, chi.URLParam(r, "ref"), needWrite)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	st := s.releaseSettingsOf(ctx, t.ID)
	if !canTell(st, a, t.ID) {
		writeErr(w, http.StatusForbidden, "only the team's announcers tick Users told (Team settings → Releases)")
		return
	}
	relID := idParam(r, "id")
	rows, err := s.shipRows(ctx, t.ID, 0)
	if err != nil {
		s.fail(w, err, "releases")
		return
	}
	uid := a.uid
	told, untested := []int64{}, 0
	for _, x := range rows {
		if x.ParentID != nil || x.isEpic || x.ReleaseID == nil || *x.ReleaseID != relID || x.ToldAt != nil {
			continue
		}
		if !x.testsDone(st) {
			untested++
			continue
		}
		if _, err := s.store.DB.ExecContext(ctx, `INSERT INTO issue_ship (issue_id, told_at, told_by, updated_at) VALUES (?,?,?,?)
			ON CONFLICT(issue_id) DO UPDATE SET told_at = excluded.told_at, told_by = excluded.told_by, updated_at = excluded.updated_at WHERE issue_ship.told_at IS NULL`,
			x.ID, store.Now(), uid, store.Now()); err != nil {
			s.fail(w, err, "release")
			return
		}
		id := x.ID
		_ = s.store.AddHistory(ctx, store.History{IssueID: &id, ActorID: &uid, Field: "users_told", ToValue: "1"})
		told = append(told, x.ID)
	}
	if len(told) > 0 {
		s.send(ctx, change{Kind: "issue", TeamIDs: []int64{t.ID}, IDs: told, ActorID: uid})
	}
	writeJSON(w, http.StatusOK, map[string]any{"told": len(told), "untested": untested})
}

func (s *Server) handleReleaseSlack(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, err := s.loadTeam(r, s.accessOf(r), chi.URLParam(r, "ref"), needAdmin)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	var ok int
	_ = s.store.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM releases WHERE id = ? AND team_id = ?`, idParam(r, "id"), t.ID).Scan(&ok)
	if ok == 0 {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	if err := s.postReleaseSlack(ctx, t, idParam(r, "id")); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ---------- a release arrives ----------

type ghRelease struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	HTMLURL     string `json:"html_url"`
	PublishedAt string `json:"published_at"`
	Draft       bool   `json:"draft"`
	Prerelease  bool   `json:"prerelease"`
}

// gitReleaseHook takes a "release" webhook (GitHub, Forgejo, Gitea).
func (s *Server) gitReleaseHook(w http.ResponseWriter, team *store.Team, body []byte) {
	var p struct {
		Action     string    `json:"action"`
		Release    ghRelease `json:"release"`
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
	}
	if err := json.Unmarshal(body, &p); err != nil || p.Release.TagName == "" {
		writeErr(w, http.StatusBadRequest, "expected a release payload")
		return
	}
	st := s.releaseSettingsOf(context.Background(), team.ID)
	switch {
	case !st.Enabled:
		writeJSON(w, http.StatusOK, map[string]any{"ignored": "release tracking is off for this team"})
		return
	case p.Action != "published" && p.Action != "released" && p.Action != "created":
		writeJSON(w, http.StatusOK, map[string]any{"ignored": "release " + p.Action})
		return
	case p.Release.Draft || p.Release.Prerelease:
		writeJSON(w, http.StatusOK, map[string]any{"ignored": "draft or pre-release"})
		return
	case st.Repo != "" && !strings.EqualFold(st.Repo, p.Repository.FullName):
		writeJSON(w, http.StatusOK, map[string]any{"ignored": "releases of " + p.Repository.FullName + " don't count (Team settings → Releases)"})
		return
	}
	run := func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		id, fresh, err := s.recordRelease(ctx, team, p.Repository.FullName, p.Release, "", false, false)
		if err != nil {
			s.log.Warn("release", "team", team.Key, "version", p.Release.TagName, "err", err)
			return
		}
		if fresh {
			_ = s.readFlags(ctx, team) // production runs the new release's flags now
			if err := s.postReleaseSlack(ctx, team, id); err != nil {
				s.log.Warn("release slack", "team", team.Key, "version", p.Release.TagName, "err", err)
			}
		}
	}
	if releaseAsync {
		go run()
	} else {
		run()
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"release": p.Release.TagName})
}

var (
	mergePRRe  = regexp.MustCompile(`^Merge pull request #(\d+) from (\S+)`)
	squashPRRe = regexp.MustCompile(`\(#(\d+)\)\s*$`)
)

// recordRelease stores a release and marks the issues it carries. prev is the
// tag before it ("" = ask GitHub). fresh = it was new (not seen before).
func (s *Server) recordRelease(ctx context.Context, team *store.Team, repo string, rel ghRelease, prev string, imported, markTold bool) (int64, bool, error) {
	published := firstNonEmpty(rel.PublishedAt, store.Now())
	if t, err := time.Parse(time.RFC3339, published); err == nil {
		published = t.UTC().Format(time.RFC3339Nano)
	}
	res, err := s.store.DB.ExecContext(ctx, `INSERT OR IGNORE INTO releases (team_id, repo, version, url, published_at, imported, auto_told, read_all, created_at) VALUES (?,?,?,?,?,?,?,1,?)`,
		team.ID, repo, rel.TagName, rel.HTMLURL, published, imported, markTold, store.Now())
	if err != nil {
		return 0, false, err
	}
	var id int64
	if err := s.store.DB.QueryRowContext(ctx, `SELECT id FROM releases WHERE team_id = ? AND repo = ? AND version = ?`, team.ID, repo, rel.TagName).Scan(&id); err != nil {
		return 0, false, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return id, false, nil
	}
	note := ""
	issues, prs, err := s.releaseIssues(ctx, team, repo, rel.TagName, prev)
	if err != nil {
		note = err.Error()
	}
	s.applyRelease(ctx, team, repo, id, rel.TagName, published, issues, prs, imported, markTold, note)
	return id, true, nil
}

// applyRelease stores what was found in a release: its pull requests, its
// issues live in it, "users told" when its issues count as told already.
func (s *Server) applyRelease(ctx context.Context, team *store.Team, repo string, id int64, version, published string, issues []int64, prs []relPR, imported, markTold bool, note string) {
	for _, pr := range prs {
		_, _ = s.store.DB.ExecContext(ctx, `INSERT INTO release_prs (team_id, repo, number, release_id, title, branch, ignored, created_at) VALUES (?,?,?,?,?,?,?,?)
			ON CONFLICT(team_id, repo, number) DO UPDATE SET release_id = COALESCE(release_prs.release_id, excluded.release_id), title = excluded.title, branch = excluded.branch`,
			team.ID, repo, pr.Number, id, pr.Title, pr.Branch, pr.bot, store.Now())
	}
	marked := s.markReleased(ctx, team, id, version, issues, imported)
	if markTold {
		for _, iid := range marked {
			_, _ = s.store.DB.ExecContext(ctx, `UPDATE issue_ship SET told_at = ?, updated_at = ? WHERE issue_id = ? AND told_at IS NULL`, published, store.Now(), iid)
		}
	}
	pendingCache.Delete(team.ID)
	if note == "" && len(issues) == 0 {
		note = "no merged pull request of this team's issues in it"
	}
	_, _ = s.store.DB.ExecContext(ctx, `UPDATE releases SET note = ? WHERE id = ?`, note, id)
	if len(marked) > 0 {
		s.send(ctx, change{Kind: "issue", TeamIDs: []int64{team.ID}, IDs: marked})
	}
}

// readReleasesAgain reads the team's recorded releases whose commits were not
// all read (before, the reader stopped after 1000 commits) once more, oldest
// first, and adds the pull requests and issues it missed. Nothing goes to Slack.
func (s *Server) readReleasesAgain(ctx context.Context, team *store.Team, repo string) error {
	type rel struct {
		id                 int64
		version, published string
		imported, autoTold bool
		readAll            bool
	}
	rows, err := s.store.DB.QueryContext(ctx, `SELECT id, version, published_at, imported, auto_told, read_all FROM releases WHERE team_id = ? AND repo = ? ORDER BY published_at, id`, team.ID, repo)
	if err != nil {
		return err
	}
	var list []rel
	for rows.Next() {
		var x rel
		if err := rows.Scan(&x.id, &x.version, &x.published, &x.imported, &x.autoTold, &x.readAll); err != nil {
			rows.Close()
			return err
		}
		list = append(list, x)
	}
	rows.Close()
	for i, x := range list {
		if x.readAll {
			continue
		}
		prev := ""
		if i > 0 {
			prev = list[i-1].version
		}
		issues, prs, err := s.releaseIssues(ctx, team, repo, x.version, prev)
		if err != nil { // tried again at the next check
			s.log.Warn("release read again", "team", team.Key, "version", x.version, "err", err)
			if ctx.Err() != nil {
				return nil
			}
			continue
		}
		s.applyRelease(ctx, team, repo, x.id, x.version, x.published, issues, prs, x.imported, x.autoTold, "")
		_, _ = s.store.DB.ExecContext(ctx, `UPDATE releases SET read_all = 1 WHERE id = ?`, x.id)
	}
	return nil
}

// relPR is a pull request merged in a range of commits (a release, or the
// development branch since the last release) and the team's issues it belongs to.
type relPR struct {
	Number   int     `json:"number"`
	Title    string  `json:"title"`
	Branch   string  `json:"branch"`
	URL      string  `json:"url"`
	IssueIDs []int64 `json:"issue_ids"`
	Ignored  bool    `json:"ignored"`
	bot      bool
}

// releaseIssues finds the team's issues in the commits between the previous
// release and this one: merged pull requests (attached to issues, or named by
// their branch or title) and identifiers in commit subjects. prs = every merged
// pull request in it, with its issues.
func (s *Server) releaseIssues(ctx context.Context, team *store.Team, repo, tag, prev string) ([]int64, []relPR, error) {
	tok := s.store.TeamGitHubToken(ctx, team.ID)
	if tok == "" {
		return nil, nil, fmt.Errorf("add a GitHub token (Team settings → Integrations) so the release's pull requests can be read")
	}
	if !repoNameRe.MatchString(repo) {
		return nil, nil, fmt.Errorf("not a GitHub repository: %s", repo)
	}
	if prev == "" {
		var list []ghRelease
		if err := githubGet(ctx, tok, "/repos/"+repo+"/releases?per_page=50", &list); err != nil {
			return nil, nil, fmt.Errorf("reading the releases: %w", err)
		}
		prev = previousTag(list, tag)
		if prev == "" {
			return nil, nil, fmt.Errorf("no earlier release to compare with")
		}
	}
	messages, err := compareMessages(ctx, tok, repo, prev, tag)
	if err != nil {
		return nil, nil, err
	}
	prs, texts := parseMerges(repo, messages)
	issues := s.matchMerges(ctx, team, prs, texts)
	return issues, prs, nil
}

// compareMessages reads all the commit messages from base to head (a big
// release has thousands; at most compareMaxPages pages of 100).
var compareMaxPages = 200

func compareMessages(ctx context.Context, tok, repo, base, head string) ([]string, error) {
	var messages []string
	for page := 1; ; page++ {
		if page > compareMaxPages {
			return nil, fmt.Errorf("comparing %s with %s: more than %d commits", base, head, compareMaxPages*100)
		}
		var cmp struct {
			TotalCommits int `json:"total_commits"`
			Commits      []struct {
				Commit struct {
					Message string `json:"message"`
				} `json:"commit"`
			} `json:"commits"`
		}
		path := fmt.Sprintf("/repos/%s/compare/%s...%s?per_page=100&page=%d", repo, url.PathEscape(base), url.PathEscape(head), page)
		if err := githubGet(ctx, tok, path, &cmp); err != nil {
			return nil, fmt.Errorf("comparing %s with %s: %w", base, head, err)
		}
		for _, c := range cmp.Commits {
			messages = append(messages, c.Commit.Message)
		}
		if len(cmp.Commits) < 100 || len(messages) >= cmp.TotalCommits {
			break
		}
	}
	return messages, nil
}

// parseMerges finds the merged pull requests in commit messages ("Merge pull
// request #N from owner/branch" + its title, or a squash "title (#N)"), and the
// subjects of other commits (they may name issues).
func parseMerges(repo string, messages []string) ([]relPR, []string) {
	var prs []relPR
	var texts []string
	seen := map[int]bool{}
	for _, msg := range messages {
		lines := strings.Split(msg, "\n")
		subject := strings.TrimSpace(lines[0])
		var pr relPR
		if m := mergePRRe.FindStringSubmatch(subject); m != nil {
			pr.Number, _ = strconv.Atoi(m[1])
			pr.Branch = m[2]
			if i := strings.Index(pr.Branch, "/"); i > 0 { // owner/branch
				pr.Branch = pr.Branch[i+1:]
			}
			for _, l := range lines[1:] { // the pull request's title
				if l = strings.TrimSpace(l); l != "" {
					pr.Title = l
					break
				}
			}
		} else if m := squashPRRe.FindStringSubmatch(subject); m != nil {
			pr.Number, _ = strconv.Atoi(m[1])
			pr.Title = strings.TrimSpace(strings.TrimSuffix(subject, m[0]))
		} else {
			// "Merge branch / remote-tracking branch / origin/x into y" only keeps a
			// branch up to date: the issues it names come with their own pull request
			if !strings.HasPrefix(subject, "Merge ") {
				texts = append(texts, subject)
			}
			continue
		}
		if pr.Number == 0 || seen[pr.Number] {
			continue
		}
		seen[pr.Number] = true
		pr.URL = fmt.Sprintf("https://github.com/%s/pull/%d", repo, pr.Number)
		pr.bot = strings.HasPrefix(pr.Branch, "dependabot/") || strings.HasPrefix(pr.Branch, "renovate/")
		pr.IssueIDs = []int64{}
		prs = append(prs, pr)
	}
	return prs, texts
}

// teamPRIssues maps the team's linked pull request addresses (lower case) to their issues.
func (s *Server) teamPRIssues(ctx context.Context, teamID int64) map[string][]int64 {
	out := map[string][]int64{}
	rows, err := s.store.DB.QueryContext(ctx, `SELECT DISTINCT lower(a.url), a.issue_id FROM attachments a JOIN issues i ON i.id = a.issue_id
		WHERE a.kind = 'pull_request' AND i.team_id = ? AND i.deleted_at IS NULL`, teamID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var u string
		var id int64
		if rows.Scan(&u, &id) == nil {
			out[u] = append(out[u], id)
		}
	}
	return out
}

// matchMerges fills each pull request's issues (linked to it, or named in its
// branch or title) and returns all issues found, with those named in other commits.
func (s *Server) matchMerges(ctx context.Context, team *store.Team, prs []relPR, texts []string) []int64 {
	linked := s.teamPRIssues(ctx, team.ID)
	seen := map[int64]bool{}
	var out []int64
	add := func(id int64) {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	idents := map[string]int64{}
	byIdent := func(text string) []int64 {
		var ids []int64
		for _, ident := range s.teamIdents(team, text) {
			id, ok := idents[ident]
			if !ok {
				if is := s.issueOfTeam(ctx, team, ident); is != nil {
					id = is.ID
				}
				idents[ident] = id
			}
			if id > 0 {
				ids = append(ids, id)
			}
		}
		return ids
	}
	for i := range prs {
		mine := map[int64]bool{}
		for _, id := range append(linked[strings.ToLower(prs[i].URL)], byIdent(s.branchIdent(team, prs[i].Branch)+"\n"+prs[i].Title)...) {
			if !mine[id] {
				mine[id] = true
				prs[i].IssueIDs = append(prs[i].IssueIDs, id)
				add(id)
			}
		}
	}
	for _, t := range texts {
		for _, id := range byIdent(t) {
			add(id)
		}
	}
	return out
}

// branchIdent is the issue a branch is for: the first identifier in its name
// ("ath-811-follow-up-on-ath-790" is ATH-811's, not ATH-790's).
func (s *Server) branchIdent(team *store.Team, branch string) string {
	if ids := s.teamIdents(team, branch); len(ids) > 0 {
		return ids[0]
	}
	return ""
}

// previousTag is the newest published, non pre-release release before tag.
func previousTag(list []ghRelease, tag string) string {
	var at string
	for _, r := range list {
		if r.TagName == tag {
			at = r.PublishedAt
		}
	}
	best, bestAt := "", ""
	for _, r := range list {
		if r.TagName == tag || r.Draft || r.Prerelease || r.PublishedAt == "" {
			continue
		}
		if at != "" && r.PublishedAt >= at {
			continue
		}
		if r.PublishedAt > bestAt {
			best, bestAt = r.TagName, r.PublishedAt
		}
	}
	return best
}

// markReleased marks issues as released in release id (not released yet, or
// last released in an older release: work merged later went out with this
// one), then their issue when all its not canceled sub-issues are live.
// Returns the ids marked.
func (s *Server) markReleased(ctx context.Context, team *store.Team, id int64, version string, issues []int64, imported bool) []int64 {
	who := s.systemActor("git")
	var marked []int64
	mark := func(iid int64) bool {
		// moving on to a newer release drops an automatic "users told" (nobody
		// ticked it): users were not told about the work in the newer one
		res, err := s.store.DB.ExecContext(ctx, `INSERT INTO issue_ship (issue_id, release_id, updated_at) VALUES (?,?,?)
			ON CONFLICT(issue_id) DO UPDATE SET release_id = excluded.release_id, updated_at = excluded.updated_at,
			  told_at = CASE WHEN issue_ship.told_by IS NULL THEN NULL ELSE issue_ship.told_at END
			WHERE issue_ship.release_id IS NULL OR (issue_ship.release_id != excluded.release_id
			  AND (SELECT published_at FROM releases WHERE id = issue_ship.release_id) < (SELECT published_at FROM releases WHERE id = excluded.release_id))`,
			iid, id, store.Now())
		if err != nil {
			return false
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return false
		}
		i := iid
		_ = s.store.AddHistory(ctx, store.History{IssueID: &i, ActorApp: who.app, Field: "released", ToValue: strconv.FormatInt(id, 10), ToLabel: version})
		marked = append(marked, iid)
		return true
	}
	parents := map[int64]bool{}
	for _, iid := range issues {
		if mark(iid) {
			var parent sql.NullInt64
			_ = s.store.DB.QueryRowContext(ctx, `SELECT parent_id FROM issues WHERE id = ?`, iid).Scan(&parent)
			if parent.Valid {
				parents[parent.Int64] = true
			}
		}
	}
	for pid := range parents {
		var open int
		err := s.store.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM issues c JOIN workflow_states cs ON cs.id = c.state_id
			LEFT JOIN issue_ship sh ON sh.issue_id = c.id
			WHERE c.parent_id = ? AND c.deleted_at IS NULL AND cs.type != 'canceled' AND sh.release_id IS NULL AND COALESCE(sh.no_release, 0) = 0`, pid).Scan(&open)
		var ok int
		_ = s.store.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM issues WHERE id = ? AND team_id = ? AND deleted_at IS NULL AND is_epic = 0`, pid, team.ID).Scan(&ok)
		if err == nil && open == 0 && ok == 1 {
			mark(pid)
		}
	}
	return marked
}

// ---------- Slack ----------

// postReleaseSlack sends "New release on production – v… These issues are now
// live" to the team's release channel (nothing when none is set).
func (s *Server) postReleaseSlack(ctx context.Context, team *store.Team, relID int64) error {
	st := s.releaseSettingsOf(ctx, team.ID)
	if st.SlackChannelID == nil {
		return nil
	}
	_, secret, err := s.slackEntries(ctx, team.ID)
	if err != nil {
		return err
	}
	hook := secret[*st.SlackChannelID]
	if hook == "" {
		return fmt.Errorf("the release channel was removed from the team's Slack channels")
	}
	var rel releaseInfo
	if err := s.store.DB.QueryRowContext(ctx, `SELECT version, url, published_at FROM releases WHERE id = ? AND team_id = ?`, relID, team.ID).
		Scan(&rel.Version, &rel.URL, &rel.PublishedAt); err != nil {
		return err
	}
	rows, err := s.shipRows(ctx, team.ID, 0)
	if err != nil {
		return err
	}
	var live []*shipRow
	notLive := 0
	for _, x := range rows {
		if x.isEpic {
			continue
		}
		if x.ParentID == nil {
			if x.ReleaseID != nil && *x.ReleaseID == relID {
				live = append(live, x)
			} else if x.ReleaseID == nil && x.StateType == "completed" && x.CompletedAt != nil && *x.CompletedAt >= st.Since {
				notLive++
			}
			continue
		}
		// a sub-issue live before its issue
		if x.ownRel != nil && *x.ownRel == relID {
			if p := rows[*x.ParentID]; p == nil || p.ReleaseID == nil || *p.ReleaseID != relID {
				live = append(live, x)
			}
		}
	}
	sort.Slice(live, func(i, j int) bool { return live[i].ID < live[j].ID })
	base := strings.TrimRight(s.cfg.BaseURL, "/")
	when := rel.PublishedAt
	if t, err := time.Parse(time.RFC3339Nano, rel.PublishedAt); err == nil {
		loc := time.Local
		if l, err := time.LoadLocation(s.cfg.Timezone); err == nil && s.cfg.Timezone != "" {
			loc = l
		}
		when = t.In(loc).Format("2 Jan 2006, 15:04")
	}
	esc := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	head := fmt.Sprintf("*New release on production – %s (%s)*", esc.Replace(rel.Version), when)
	var lines []string
	for i, x := range live {
		if i == 40 {
			lines = append(lines, fmt.Sprintf("…and %d more", len(live)-40))
			break
		}
		who := ""
		switch x.Requested {
		case "client":
			who = " – " + esc.Replace(firstNonEmpty(x.ClientName, "Client"))
		case "internal":
			who = " – Internal"
		}
		part := ""
		if x.ParentID != nil {
			if p := rows[*x.ParentID]; p != nil {
				part = " (part of " + p.Identifier + ")"
			}
		}
		lines = append(lines, fmt.Sprintf("• <%s/issue/%s|%s> %s%s%s", base, x.Identifier, x.Identifier, esc.Replace(x.Title), part, who))
	}
	list := "These issues are now live:\n" + strings.Join(lines, "\n")
	if len(live) == 0 {
		list = "No issues of " + esc.Replace(team.Name) + " were found in it."
	}
	blocks := []map[string]any{
		{"type": "section", "text": map[string]string{"type": "mrkdwn", "text": head}},
		{"type": "section", "text": map[string]string{"type": "mrkdwn", "text": list}},
	}
	if notLive > 0 {
		word := "issues are"
		if notLive == 1 {
			word = "issue is"
		}
		blocks = append(blocks, map[string]any{"type": "context", "elements": []map[string]string{{"type": "mrkdwn", "text": fmt.Sprintf("%d %s done but not live yet.", notLive, word)}}})
	}
	if base != "" {
		blocks = append(blocks, map[string]any{"type": "actions", "elements": []map[string]any{{
			"type": "button", "text": map[string]string{"type": "plain_text", "text": "Open Releases view"}, "url": base + "/team/" + team.Key + "/releases"}}})
	}
	text := strings.ReplaceAll(head, "*", "") + "\n" + list
	body, _ := json.Marshal(map[string]any{"text": text, "blocks": blocks, "unfurl_links": false})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, hook, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	sendErr := ""
	res, err := slackHTTP.Do(req)
	if err != nil {
		sendErr = "Slack could not be reached: " + err.Error()
	} else {
		reply, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			sendErr = "Slack refused it: " + firstNonEmpty(strings.TrimSpace(string(reply)), res.Status)
		}
	}
	if sendErr != "" {
		_, _ = s.store.DB.ExecContext(ctx, `UPDATE releases SET slack_error = ? WHERE id = ?`, sendErr, relID)
		return fmt.Errorf("%s", sendErr)
	}
	_, _ = s.store.DB.ExecContext(ctx, `UPDATE releases SET slack_posted_at = ?, slack_error = '' WHERE id = ?`, store.Now(), relID)
	s.send(ctx, change{Kind: "team", TeamIDs: []int64{team.ID}, IDs: []int64{team.ID}})
	return nil
}

// ---------- past releases ----------

// handleImportReleases reads the repository's last releases from GitHub (oldest
// first, without Slack messages), so the history and "released" are there from day one.
func (s *Server) handleImportReleases(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, err := s.loadTeam(r, s.accessOf(r), chi.URLParam(r, "ref"), needAdmin)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	var in struct {
		Count    int  `json:"count"`
		MarkTold bool `json:"mark_told"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	if in.Count < 1 || in.Count > 30 {
		in.Count = 10
	}
	st := s.releaseSettingsOf(ctx, t.ID)
	repo := st.Repo
	if repo == "" {
		writeErr(w, http.StatusBadRequest, "choose the repository whose releases go to production first")
		return
	}
	tok := s.store.TeamGitHubToken(ctx, t.ID)
	if tok == "" {
		writeErr(w, http.StatusBadRequest, "add a GitHub token in Team settings → Integrations first")
		return
	}
	var list []ghRelease
	if err := githubGet(ctx, tok, "/repos/"+repo+"/releases?per_page=50", &list); err != nil {
		writeErr(w, http.StatusBadGateway, "reading the releases: "+err.Error())
		return
	}
	var pub []ghRelease
	for _, x := range list {
		if !x.Draft && !x.Prerelease && x.PublishedAt != "" {
			pub = append(pub, x)
		}
	}
	sort.Slice(pub, func(i, j int) bool { return pub[i].PublishedAt < pub[j].PublishedAt })
	start := max(0, len(pub)-in.Count)
	if start == 0 && len(pub) > 0 {
		start = 1 // the oldest one has nothing to compare with
	}
	added, issues := 0, 0
	notes := []string{}
	for i := start; i < len(pub); i++ {
		id, fresh, err := s.recordRelease(ctx, t, repo, pub[i], pub[i-1].TagName, true, in.MarkTold)
		if err != nil {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		if !fresh {
			continue
		}
		added++
		var n int
		var note string
		_ = s.store.DB.QueryRowContext(ctx, `SELECT (SELECT COUNT(1) FROM issue_ship WHERE release_id = ?), note FROM releases WHERE id = ?`, id, id).Scan(&n, &note)
		issues += n
		if note != "" && n == 0 {
			notes = append(notes, pub[i].TagName+": "+note)
		}
	}
	if added > 0 {
		var oldest string
		_ = s.store.DB.QueryRowContext(ctx, `SELECT MIN(published_at) FROM releases WHERE team_id = ?`, t.ID).Scan(&oldest)
		if oldest != "" && (st.Since == "" || oldest < st.Since) {
			st.Since = oldest
			_ = s.saveReleaseSettings(ctx, t.ID, st)
		}
	}
	s.send(ctx, change{Kind: "team", TeamIDs: []int64{t.ID}, IDs: []int64{t.ID}})
	writeJSON(w, http.StatusOK, map[string]any{"releases": added, "issues": issues, "notes": notes})
}

// ---------- checking GitHub (when its webhooks can't reach this box) ----------

// releaseChecks remembers each team's last check: when, and what went wrong.
var releaseChecks sync.Map // team id → releaseCheck

type releaseCheck struct {
	At    string `json:"at"`
	Error string `json:"error"`
	Found int    `json:"found"`
}

// releaseLoop asks GitHub for new releases of every tracking team every few
// minutes: GitHub can't deliver webhooks to a box only reachable privately.
func (s *Server) releaseLoop(ctx context.Context) {
	tick := time.NewTicker(3 * time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		rows, err := s.store.DB.QueryContext(ctx, `SELECT team_id FROM team_releases WHERE enabled = 1 AND repo != ''`)
		if err != nil {
			continue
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
			if t, err := s.store.GetTeam(ctx, id); err == nil && t.ArchivedAt == nil {
				_, _ = s.checkReleases(ctx, t)
				s.pagesOf(ctx, t, s.pendingOf(ctx, t, true), 8*time.Minute)
				s.flagsDue(ctx, t)
				s.readPRFlags(ctx, t, 30)
				s.autoTest(ctx, t, 15)
			}
		}
	}
}

// checkReleases records the repository's releases published since tracking
// started that are not known yet (each new one also goes to Slack).
func (s *Server) checkReleases(ctx context.Context, team *store.Team) (int, error) {
	st := s.releaseSettingsOf(ctx, team.ID)
	tok := s.store.TeamGitHubToken(ctx, team.ID)
	if !st.Enabled || st.Repo == "" || tok == "" {
		return 0, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	found, err := func() (int, error) {
		var list []ghRelease
		if err := githubGet(ctx, tok, "/repos/"+st.Repo+"/releases?per_page=20", &list); err != nil {
			return 0, fmt.Errorf("reading the releases of %s: %w", st.Repo, err)
		}
		var pub []ghRelease
		for _, x := range list {
			if !x.Draft && !x.Prerelease && x.PublishedAt != "" {
				pub = append(pub, x)
			}
		}
		sort.Slice(pub, func(i, j int) bool { return pub[i].PublishedAt < pub[j].PublishedAt })
		since, _ := time.Parse(time.RFC3339Nano, st.Since)
		found := 0
		for i, x := range pub {
			at, err := time.Parse(time.RFC3339, x.PublishedAt)
			if err != nil || at.Before(since) {
				continue
			}
			prev := ""
			if i > 0 {
				prev = pub[i-1].TagName
			}
			id, fresh, err := s.recordRelease(ctx, team, st.Repo, x, prev, false, false)
			if err != nil {
				return found, err
			}
			if fresh {
				found++
				_ = s.readFlags(ctx, team) // production runs the new release's flags now
				if err := s.postReleaseSlack(ctx, team, id); err != nil {
					s.log.Warn("release slack", "team", team.Key, "version", x.TagName, "err", err)
				}
			}
		}
		return found, s.readReleasesAgain(ctx, team, st.Repo)
	}()
	chk := releaseCheck{At: store.Now(), Found: found}
	if err != nil {
		chk.Error = err.Error()
		s.log.Warn("release check", "team", team.Key, "err", err)
	}
	releaseChecks.Store(team.ID, chk)
	return found, err
}

func (s *Server) handleCheckReleases(w http.ResponseWriter, r *http.Request) {
	t, err := s.loadTeam(r, s.accessOf(r), chi.URLParam(r, "ref"), needWrite)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	n, err := s.checkReleases(r.Context(), t)
	s.pagesOf(r.Context(), t, s.pendingOf(r.Context(), t, true), 0)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"found": n})
}
