package server

// "Think it through": an issue put to a panel of the person's models in
// Pocket AI (several models answer alone, see each other's answers without
// names, one writes the outcome) to get a plan, ideas or a verdict before
// anyone codes. Pocket AI runs it on the person's default line-up over the
// "ai" app link (panels:write); the participants on the code folder's machine
// may look at the team's code, never change it. The panel is the person's own
// record on the issue (draft_id "panel:<id>"), listed with its conversations.

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

const panelPrefix = "panel:"

// issuePanelKind is one way of thinking an issue through: the Pocket AI panel
// kind and the question it is started with (%[1]s = the identifier).
type issuePanelKind struct {
	Kind, Label, Question string
}

var issuePanelKinds = map[string]issuePanelKind{
	"plan":       {"ask", "Plan", `Write a plan to get %[1]s done: the approach and why you chose it over the alternatives, the steps in order (each small enough to do and check on its own) with the parts of the code or the system each one touches, how to test it, the risks and open questions, and what is out of scope.`},
	"brainstorm": {"brainstorm", "Brainstorm", `Ideas for %[1]s: ways to solve or approach it, what it could also cover or leave out, and what could be done differently or better than the issue says.`},
	// the issue's pull requests: Pocket AI reads them with gh on the code folder's machine
	"review":  {"review", "PR review", `Review how the pull request(s) in the material implement %[1]s: does the change do what the issue asks (and nothing it should not), is it correct, what is missing (tests, edge cases, error handling, migrations, docs), and what is risky. Point to the file and line for every finding.`},
	"council": {"council", "Council", `Judge %[1]s and the approach it describes: is it worth doing as described, is the approach right, what are the risks, and what has to change before anyone starts?`},
}

// panelLookNote tells the participants about the code folder (only those on
// its machine get it as their working folder).
const panelLookNote = "\n\nIf your working folder is the project's code, read the parts that matter before you answer and ground what you say in them. Do not change any files."

// panelSibling reaches Pocket AI for the person with panels:write only, so
// Code with Pocket AI keeps working while this link is switched off.
func (s *Server) panelSibling(ctx context.Context) (*sibling, error) {
	sb, err := s.siblingFor(ctx, userFrom(ctx), aiApp.only("panels:write"))
	if err != nil {
		return nil, fmt.Errorf("Pocket AI panels: %w", err)
	}
	return sb, nil
}

type issuePanelIn struct {
	Kind string `json:"kind"`
	Note string `json:"note"`
	// Code: the participants may look at the code folder (the team's, or the person's own)
	Code *bool `json:"code"`
}

func (in *issuePanelIn) check() (issuePanelKind, string) {
	k, ok := issuePanelKinds[in.Kind]
	if !ok {
		return k, "kind is plan, brainstorm, council or review"
	}
	if len(in.Note) > 8000 {
		return k, "keep the note under 8,000 characters"
	}
	return k, ""
}

// linkedPanel is Pocket AI's answer about a panel an app started.
type linkedPanel struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"` // running | done | failed | stopped
	URL    string `json:"url"`
}

// startIssuePanel puts the issue to a panel and returns it with its address.
func (s *Server) startIssuePanel(ctx context.Context, in issuePanelIn, k issuePanelKind, ci codeIssue, tai *store.TeamAI, ref string) (*linkedPanel, error) {
	hostID := tai.HostID
	sb, err := s.panelSibling(ctx)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	writeIssue(&b, ci, false)
	question := fmt.Sprintf(k.Question, ci.Identifier+" ("+ci.Title+")")
	if n := strings.TrimSpace(in.Note); n != "" {
		question += "\n\n" + n
	}
	look := ci.Cwd != "" && (in.Code == nil || *in.Code)
	if look {
		question += panelLookNote
	}
	title := k.Label + ": " + ci.Identifier + " " + ci.Title
	if r := []rune(title); len(r) > 140 {
		title = string(r[:139]) + "…"
	}
	// a draft: the person looks it over in Pocket AI's New panel sheet (question, background,
	// who takes part, on which machine) and starts it there
	body := map[string]any{"kind": k.Kind, "question": question, "material": strings.TrimSpace(b.String()), "title": title, "draft": true,
		// what comes of it (Implement a phase, Continue with this) is the issue's: listed with its
		// conversations, with the team's context like Code with Pocket AI
		"ref": ref, "ref_url": ci.URL, "ref_label": ci.Identifier + " " + ci.Title, "system": panelSystem(ci, tai)}
	if look {
		body["cwd"] = ci.Cwd
		if hostID != 0 {
			body["host_id"] = hostID
		}
	}
	if in.Kind == "review" {
		if len(ci.PRs) == 0 {
			return nil, badRequestErr("Link a pull request to the issue first: the panel reviews its changes")
		}
		prs := ci.PRs
		if len(prs) > 3 { // the newest three
			prs = prs[len(prs)-3:]
		}
		body["prs"] = prs
	}
	var p linkedPanel
	// reading pull requests on the code's machine takes a while
	if err := sb.callWith(ctx, slowSiblingHTTP, http.MethodPost, "/api/v1/link/panels", body, &p); err != nil {
		return nil, fmt.Errorf("Pocket AI: %w", err)
	}
	if p.URL != "" && !strings.HasPrefix(p.URL, "http") {
		p.URL = sb.public + p.URL
	}
	return &p, nil
}

// handleStartIssuePanel: POST /issues/{ref}/panel {kind: plan|brainstorm|council, note?, code?}
func (s *Server) handleStartIssuePanel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in issuePanelIn
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	k, bad := in.check()
	if bad != "" {
		writeErr(w, http.StatusBadRequest, bad)
		return
	}
	a := s.accessOf(r)
	is, err := s.loadIssue(r, a, chi.URLParam(r, "ref"), needRead)
	if err != nil {
		s.fail(w, err, "issue")
		return
	}
	team, err := s.store.GetTeam(ctx, is.TeamID)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	tai, own, err := s.aiFor(ctx, team.ID, me(r))
	if err != nil {
		s.fail(w, err, "team ai")
		return
	}
	cwd := s.codeCwd(ctx, tai, own, is.ProjectID) // "" = no code to look at: the panel reads the issue only
	ci := s.codeIssueOf(r, a, is, team.Name, cwd)
	p, err := s.startIssuePanel(ctx, in, k, ci, tai, is.Identifier)
	if err != nil {
		writeErr(w, panelErrCode(err), err.Error())
		return
	}
	_ = s.store.SaveThread(ctx, &store.IssueThread{IssueID: is.ID, UserID: me(r), DraftID: panelPrefix + p.ID, Action: "Panel · " + k.Label,
		Cwd: panelCwd(ci.Cwd, in), URL: p.URL, State: firstNonEmpty(panelStatus(p.Status), "draft")})
	writeJSON(w, http.StatusCreated, map[string]any{"url": p.URL, "panel_id": p.ID, "title": p.Title})
}

// handleRemoteStartIssuePanel: the same for a connected instance's issue, in
// the person's own folder for that team.
func (s *Server) handleRemoteStartIssuePanel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rem := remoteFrom(ctx)
	var in issuePanelIn
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	k, bad := in.check()
	if bad != "" {
		writeErr(w, http.StatusBadRequest, bad)
		return
	}
	is, err := s.issueInfoOf(r, needRead)
	if err != nil {
		s.fail(w, err, "issue")
		return
	}
	ri := is.Remote
	tai, _, err := s.remoteTeamAI(r, rem, ri.Team.Key)
	if err != nil {
		s.fail(w, err, "team ai")
		return
	}
	ci := s.remoteCodeIssue(r, rem, ri, tai.Cwd)
	p, err := s.startIssuePanel(ctx, in, k, ci, tai, remoteRef(rem, ri.Identifier))
	if err != nil {
		writeErr(w, panelErrCode(err), err.Error())
		return
	}
	_ = s.store.SaveRemoteThread(ctx, &store.RemoteThread{RemoteID: rem.ID, Issue: ri.Identifier, DraftID: panelPrefix + p.ID, Action: "Panel · " + k.Label,
		Cwd: panelCwd(ci.Cwd, in), URL: p.URL, State: firstNonEmpty(panelStatus(p.Status), "draft")})
	writeJSON(w, http.StatusCreated, map[string]any{"url": p.URL, "panel_id": p.ID, "title": p.Title})
}

// panelCwd is the folder the panel could look at, short ("" = none).
func panelCwd(cwd string, in issuePanelIn) string {
	if cwd == "" || (in.Code != nil && !*in.Code) {
		return ""
	}
	return shortCwd(cwd)
}

// panelRec is an issue's panel record, local or connected.
type panelRec struct {
	DraftID, Action, Cwd, URL, State, CreatedAt, UpdatedAt string
	save                                                   func(state, url string)
}

// panelStatus is a panel's state in the conversations' words.
func panelStatus(status string) string {
	switch status {
	case "running", "draft":
		return status
	case "failed":
		return "error"
	case "":
		return "idle"
	}
	return "idle" // done, stopped
}

// panelRows are the issue's panels as conversation rows. Only running ones
// are asked about (a finished panel stays as it was); one deleted in Pocket AI
// drops off.
func (s *Server) panelRows(ctx context.Context, ident string, recs []panelRec) []codeThread {
	out := []codeThread{}
	var sb *sibling
	asked := false
	for _, rec := range recs {
		state := rec.State
		if state == "running" || state == "draft" { // a draft: until the person starts it in Pocket AI
			if !asked {
				sb, _ = s.panelSibling(ctx)
				asked = true
			}
			if sb != nil {
				var p linkedPanel
				err := sb.call(ctx, http.MethodGet, "/api/v1/link/panels/"+url.PathEscape(strings.TrimPrefix(rec.DraftID, panelPrefix)), nil, &p)
				switch {
				case err == nil:
					state = panelStatus(p.Status)
					if p.URL != "" { // started: from the draft's link to the panel's own
						if !strings.HasPrefix(p.URL, "http") {
							p.URL = sb.public + p.URL
						}
						if p.URL != rec.URL && rec.save != nil {
							rec.URL = p.URL
							rec.save(state, rec.URL)
						}
					}
				case strings.Contains(err.Error(), " 404 "):
					state = "deleted"
				}
				if state != rec.State && rec.save != nil {
					rec.save(state, rec.URL)
				}
			}
		}
		if state == "deleted" {
			continue
		}
		name := "A panel of your models"
		if rec.Cwd != "" {
			name += ", looking at " + rec.Cwd
		}
		out = append(out, codeThread{DraftID: rec.DraftID, Title: ident + " · " + name, Status: state, Action: rec.Action, URL: rec.URL,
			CreatedAt: rec.CreatedAt, UpdatedAt: rec.UpdatedAt, Panel: true, PullRequests: []string{}})
	}
	return out
}

func (s *Server) issuePanelRows(ctx context.Context, is *store.Issue, uid int64) []codeThread {
	list, err := s.store.IssuePanels(ctx, is.ID, uid)
	if err != nil || len(list) == 0 {
		return nil
	}
	recs := make([]panelRec, 0, len(list))
	for _, t := range list {
		t := t
		recs = append(recs, panelRec{DraftID: t.DraftID, Action: t.Action, Cwd: t.Cwd, URL: t.URL, State: t.State, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
			save: func(state, url string) { t.State, t.URL = state, url; _ = s.store.SaveThread(ctx, &t) }})
	}
	return s.panelRows(ctx, is.Identifier, recs)
}

func (s *Server) remotePanelRows(ctx context.Context, rem *store.Remote, ident string) []codeThread {
	list, err := s.store.RemoteIssuePanels(ctx, rem.ID, ident)
	if err != nil || len(list) == 0 {
		return nil
	}
	recs := make([]panelRec, 0, len(list))
	for _, t := range list {
		t := t
		recs = append(recs, panelRec{DraftID: t.DraftID, Action: t.Action, Cwd: t.Cwd, URL: t.URL, State: t.State, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
			save: func(state, url string) { t.State, t.URL = state, url; _ = s.store.SaveRemoteThread(ctx, &t) }})
	}
	return s.panelRows(ctx, ident, recs)
}

// withPanels puts the panels among the conversations, newest first.
func withPanels(list, panels []codeThread) []codeThread {
	if len(panels) == 0 {
		return list
	}
	out := append(list, panels...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].CreatedAt > out[j].CreatedAt })
	return out
}

// badRequestErr is a reason the panel cannot start that the person can fix.
type badRequestErr string

func (e badRequestErr) Error() string { return string(e) }

func panelErrCode(err error) int {
	if _, ok := err.(badRequestErr); ok {
		return http.StatusBadRequest
	}
	return http.StatusBadGateway
}

// panelSystem is the hidden context of the conversations started from an
// issue's panel: the team's, as for Code with Pocket AI, and the branch to work on.
func panelSystem(ci codeIssue, tai *store.TeamAI) string {
	_, _, system := buildCodePrompt("chat", "", ci, tai, false, nil)
	branch := ci.Branch
	if !tai.LinkRefs {
		branch = "a new branch with a short descriptive name"
	}
	return system + "\n\n## Started from a panel\nThis conversation was started from a panel of models about the issue (a plan, a review or ideas). Before you change code for it, switch to a branch for it (create it if needed): " + branch + ". Do not push unless the person asks."
}

// deleteLinkedPanel throws a panel (or the draft of one) away in Pocket AI;
// one already gone there is fine.
func (s *Server) deleteLinkedPanel(ctx context.Context, draftID string) error {
	sb, err := s.panelSibling(ctx)
	if err != nil {
		return err
	}
	err = sb.call(ctx, http.MethodDelete, "/api/v1/link/panels/"+url.PathEscape(strings.TrimPrefix(draftID, panelPrefix)), nil, nil)
	if err != nil && !strings.Contains(err.Error(), " 404 ") {
		return fmt.Errorf("Pocket AI: %w", err)
	}
	return nil
}
