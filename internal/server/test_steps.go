package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// How to test an issue: the steps a user tester follows, in plain words, so
// nobody has to work out from a ticket what there is to try. Pocket AI writes
// them: it reads the issue, its pull requests and the code of the screens they
// touch, on the team's machine, in a conversation that runs in the background;
// the answer becomes the issue's "How to test" (everyone who may read the
// issue sees it, also on the testers' list on Releases). A person can correct
// the text or write it by hand, and ask for a new one with a note.
//
// A team can let them be written by themselves when an issue goes to its user
// testers (off by default). They are then written as the person who switched
// that on, who also lends their Pocket AI to teammates without one of their
// own when those ask for steps.

func init() {
	extraRoutes = append(extraRoutes, func(s *Server, r chi.Router) {
		r.Get("/issues/{ref}/test-steps", s.handleTestSteps)
		r.Put("/issues/{ref}/test-steps", s.handlePutTestSteps)
		r.Post("/issues/{ref}/test-steps/write", s.handleWriteTestSteps)
		r.Post("/issues/{ref}/test-steps/stop", s.handleStopTestSteps)
		r.Get("/teams/{ref}/test-steps", s.handleTeamTestSteps)
		r.Put("/teams/{ref}/test-steps", s.handlePutTeamTestSteps)
	})
}

const (
	testStepsMax     = 24 << 10         // the text kept, in bytes
	testStepsPoll    = 8 * time.Second  // how often a writing is asked for (Server.stepsPoll; tests ask faster)
	testStepsFor     = 45 * time.Minute // a writing that takes longer is given up
	testStepsWait    = 5 * time.Minute  // a writing that started by itself and waits for an OK longer is given up
	testStepsAtOnce  = 2                // writings a team has under way by themselves
	testStepsRetry   = 30 * time.Minute // a failed try that started by itself waits this long
	testStepsTries   = 3                // tries by themselves per issue
	testStepsNoteMax = 2000
)

// stepsNow is the clock of the writings (tests set it).
var stepsNow = time.Now

// testStepsOut is an issue's steps as the page gets them (null when it has
// none and nobody asked for them).
// viewer: who reads it (the way to the conversation in Pocket AI is for the
// person whose Pocket AI it is: nobody else can open it).
func (s *Server) testStepsOut(ctx context.Context, issueID, viewer int64) *store.TestSteps {
	t, err := s.store.GetTestSteps(ctx, issueID)
	if err != nil {
		return nil
	}
	if t.State == "writing" {
		s.watchTestSteps(t.IssueID)
	}
	if t.State != "writing" || t.RunAs == nil || *t.RunAs != viewer {
		t.URL = ""
	}
	return t
}

func (s *Server) handleTestSteps(w http.ResponseWriter, r *http.Request) {
	is, err := s.loadIssue(r, s.accessOf(r), chi.URLParam(r, "ref"), needRead)
	if err != nil {
		s.fail(w, err, "issue")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"test_steps": s.testStepsOut(r.Context(), is.ID, me(r))})
}

// handlePutTestSteps: a person writes or corrects the steps (an empty body
// takes them away).
func (s *Server) handlePutTestSteps(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Body string `json:"body"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	ctx := r.Context()
	is, err := s.loadIssue(r, s.accessOf(r), chi.URLParam(r, "ref"), needWrite)
	if err != nil {
		s.fail(w, err, "issue")
		return
	}
	body := strings.TrimSpace(strings.ReplaceAll(in.Body, "\r\n", "\n"))
	if len(body) > testStepsMax {
		writeErr(w, http.StatusBadRequest, "keep the test steps under 24 KB")
		return
	}
	had := s.testStepsOut(ctx, is.ID, me(r))
	if body == "" && had != nil && had.State == "writing" {
		writeErr(w, http.StatusConflict, "Pocket AI is writing the steps right now; stop it first")
		return
	}
	if had != nil && had.Body == body {
		writeJSON(w, http.StatusOK, map[string]any{"test_steps": had})
		return
	}
	if err := s.store.WriteTestSteps(ctx, is.ID, me(r), body); err != nil {
		s.fail(w, err, "test steps")
		return
	}
	what, label := "edited", "Test steps edited"
	switch {
	case body == "":
		what, label = "removed", "Test steps removed"
	case had == nil || had.Body == "":
		what, label = "written", "Test steps written"
	}
	if had != nil || body != "" {
		_ = s.store.AddHistory(ctx, store.History{IssueID: &is.ID, ActorID: ptr(me(r)), Field: "test_steps", ToValue: what, ToLabel: label})
	}
	s.send(ctx, change{Kind: "issue", TeamIDs: []int64{is.TeamID}, IDs: []int64{is.ID}, ActorID: me(r)})
	writeJSON(w, http.StatusOK, map[string]any{"test_steps": s.testStepsOut(ctx, is.ID, me(r))})
}

// handleWriteTestSteps asks Pocket AI for the steps (again, when there are
// some: the ones there stay until the new ones are in).
func (s *Server) handleWriteTestSteps(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Note string `json:"note"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	ctx := r.Context()
	is, err := s.loadIssue(r, s.accessOf(r), chi.URLParam(r, "ref"), needWrite)
	if err != nil {
		s.fail(w, err, "issue")
		return
	}
	note := strings.TrimSpace(in.Note)
	if len(note) > testStepsNoteMax {
		writeErr(w, http.StatusBadRequest, "keep the note under 2,000 characters")
		return
	}
	if err := s.writeTestSteps(ctx, is, me(r), note, false); err != nil {
		var se stepsError
		if errors.As(err, &se) {
			writeErr(w, se.status, se.msg)
			return
		}
		s.fail(w, err, "test steps")
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"test_steps": s.testStepsOut(ctx, is.ID, me(r))})
}

// handleStopTestSteps gives a writing up (the conversation in Pocket AI stays
// with whoever it runs as).
func (s *Server) handleStopTestSteps(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	is, err := s.loadIssue(r, s.accessOf(r), chi.URLParam(r, "ref"), needWrite)
	if err != nil {
		s.fail(w, err, "issue")
		return
	}
	was, _ := s.store.GetTestSteps(ctx, is.ID)
	if ok, _ := s.store.FailTestSteps(ctx, is.ID, "", "Stopped"); ok {
		s.send(ctx, change{Kind: "issue", TeamIDs: []int64{is.TeamID}, IDs: []int64{is.ID}})
		if was != nil {
			s.dropStepsThread(ctx, was) // or it would go on working, or wait for an OK for ever
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"test_steps": s.testStepsOut(ctx, is.ID, me(r))})
}

// ---------- the team's choices ----------

type teamTestStepsOut struct {
	store.TeamTestSteps
	AutoByName string `json:"auto_by_name"`
}

func (s *Server) teamTestStepsOut(ctx context.Context, teamID int64) teamTestStepsOut {
	out := teamTestStepsOut{TeamTestSteps: s.store.GetTeamTestSteps(ctx, teamID)}
	if out.AutoBy != nil {
		if u, err := s.store.GetUser(ctx, *out.AutoBy); err == nil && u != nil {
			out.AutoByName = firstNonEmpty(u.Name, u.Email)
		}
	}
	return out
}

func (s *Server) handleTeamTestSteps(w http.ResponseWriter, r *http.Request) {
	t, err := s.loadTeam(r, s.accessOf(r), chi.URLParam(r, "ref"), needRead)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	writeJSON(w, http.StatusOK, s.teamTestStepsOut(r.Context(), t.ID))
}

// handlePutTeamTestSteps: a team admin switches the writing by itself and
// says what every test needs to know. Whoever switches it on is the person
// the steps are written as.
func (s *Server) handlePutTeamTestSteps(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Auto  *bool   `json:"auto"`
		Guide *string `json:"guide"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	ctx := r.Context()
	t, err := s.loadTeam(r, s.accessOf(r), chi.URLParam(r, "ref"), needAdmin)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	st := s.store.GetTeamTestSteps(ctx, t.ID)
	if in.Guide != nil {
		g := strings.TrimSpace(strings.ReplaceAll(*in.Guide, "\r\n", "\n"))
		if len(g) > 4000 {
			writeErr(w, http.StatusBadRequest, "keep the note for every test under 4,000 characters")
			return
		}
		st.Guide = g
	}
	if in.Auto != nil {
		if *in.Auto && (!st.Auto || st.AutoBy == nil) {
			u := userFrom(ctx)
			if _, _, err := s.testStepsSetup(ctx, t.ID, nil, u); err != nil {
				writeErr(w, http.StatusBadRequest, "The steps would be written with your Pocket AI, and that doesn't work yet: "+err.Error())
				return
			}
			st.AutoBy = ptr(u.ID)
		}
		if !*in.Auto {
			st.AutoBy = nil
		}
		st.Auto = *in.Auto
	}
	if err := s.store.SaveTeamTestSteps(ctx, t.ID, st); err != nil {
		s.fail(w, err, "test steps settings")
		return
	}
	writeJSON(w, http.StatusOK, s.teamTestStepsOut(ctx, t.ID))
}

// ---------- asking Pocket AI ----------

// stepsError is a refusal the person can do something about.
type stepsError struct {
	status int
	msg    string
}

func (e stepsError) Error() string { return e.msg }

// testStepsSetup checks that a person's Pocket AI can write steps for the
// team: they may change its issues, it has a code folder and their Pocket AI
// answers.
func (s *Server) testStepsSetup(ctx context.Context, teamID int64, projectID *int64, u *store.User) (*store.TeamAI, string, error) {
	if u == nil {
		return nil, "", errors.New("the person is gone")
	}
	if !s.accessFor(ctx, u.ID).can(teamID, needWrite) {
		return nil, "", errors.New("they may not change this team's issues")
	}
	tai, own, err := s.aiFor(ctx, teamID, u.ID)
	if err != nil {
		return nil, "", err
	}
	cwd := s.codeCwd(ctx, tai, own, projectID)
	if cwd == "" {
		return nil, "", errors.New("the team has no code folder yet (Team settings → Pocket AI)")
	}
	if _, err := s.siblingFor(ctx, u, aiApp); err != nil {
		return nil, "", fmt.Errorf("Pocket AI is not connected: %w", err)
	}
	return tai, cwd, nil
}

// testStepsRunner picks whose Pocket AI writes an issue's steps: the person
// asking when theirs is set up, else the person the team's steps are written
// as (Team settings → Releases). by 0 = by itself: only the latter.
func (s *Server) testStepsRunner(ctx context.Context, is *store.Issue, by int64) (*store.User, *store.TeamAI, string, error) {
	var first error
	try := func(uid int64) (*store.User, *store.TeamAI, string, bool) {
		u, err := s.store.GetUser(ctx, uid)
		if err != nil {
			return nil, nil, "", false
		}
		tai, cwd, err := s.testStepsSetup(ctx, is.TeamID, is.ProjectID, u)
		if err != nil {
			if first == nil {
				first = err
			}
			return nil, nil, "", false
		}
		return u, tai, cwd, true
	}
	if by != 0 {
		if u, tai, cwd, ok := try(by); ok {
			return u, tai, cwd, nil
		}
	}
	if st := s.store.GetTeamTestSteps(ctx, is.TeamID); st.Auto && st.AutoBy != nil && *st.AutoBy != by {
		if u, tai, cwd, ok := try(*st.AutoBy); ok {
			return u, tai, cwd, nil
		}
	}
	if first == nil {
		first = errors.New("nobody's Pocket AI is set up for it")
	}
	return nil, nil, "", first
}

// writeTestSteps starts the writing of an issue's steps. by: who asked (0 =
// by itself).
func (s *Server) writeTestSteps(ctx context.Context, is *store.Issue, by int64, note string, auto bool) error {
	if is.DeletedAt != nil {
		return stepsError{http.StatusBadRequest, "the issue is in the trash"}
	}
	asked := (*int64)(nil)
	if by != 0 {
		asked = &by
	}
	u, tai, cwd, err := s.testStepsRunner(ctx, is, by)
	if err != nil {
		if auto {
			_ = s.store.NoteTestStepsFailure(ctx, is.ID, asked, true, clip(err.Error(), 400))
		}
		return stepsError{http.StatusBadRequest, "Pocket AI can't write the steps: " + err.Error() + ". Write them by hand, or ask a teammate whose Pocket AI is set up for this team."}
	}
	won, err := s.store.StartTestSteps(ctx, &store.TestSteps{IssueID: is.ID, RunAs: &u.ID, AskedBy: asked, Auto: auto, Note: note})
	if err != nil {
		return err
	}
	if !won {
		return stepsError{http.StatusConflict, "Pocket AI is already writing the steps"}
	}
	s.send(ctx, change{Kind: "issue", TeamIDs: []int64{is.TeamID}, IDs: []int64{is.ID}})
	fail := func(why string) error {
		_, _ = s.store.FailTestSteps(ctx, is.ID, "", clip(why, 400))
		s.send(ctx, change{Kind: "issue", TeamIDs: []int64{is.TeamID}, IDs: []int64{is.ID}})
		return stepsError{http.StatusBadGateway, why}
	}
	sb, err := s.siblingFor(ctx, u, aiApp)
	if err != nil {
		return fail("Pocket AI is not connected: " + err.Error())
	}
	title, text, system, files := s.testStepsPrompt(ctx, is, u, tai, cwd, note)
	body := map[string]any{"cwd": cwd, "title": title, "text": text, "system": system, "source": "projects", "start": true,
		"ref": is.Identifier, "ref_url": strings.TrimRight(s.cfg.BaseURL, "/") + "/issue/" + is.Identifier, "ref_label": is.Identifier + " " + is.Title}
	if len(files) > 0 {
		body["files"] = files
	}
	// nobody sits in this conversation: with a mode that asks before commands
	// it would stand still at the first one, so it runs in the one that asks
	// only for what is risky (the prompt allows it to read, nothing else)
	mode := tai.Mode
	var opts agentOptions
	if err := sb.call(ctx, http.MethodGet, "/api/v1/link/agent-options", nil, &opts); err == nil {
		mode = opts.unattendedMode(tai.Provider, tai.Mode)
	}
	for k, v := range map[string]string{"provider": tai.Provider, "model": tai.Model, "effort": tai.Effort, "mode": mode} {
		if v != "" {
			body[k] = v
		}
	}
	if tai.HostID != 0 {
		body["host_id"] = tai.HostID
	} else if tai.AccountID != nil {
		body["account_id"] = *tai.AccountID
	}
	var draft struct {
		ID     string `json:"id"`
		URL    string `json:"url"`
		Status string `json:"status"`
	}
	if err := sb.callWith(ctx, slowSiblingHTTP, http.MethodPost, "/api/v1/link/drafts", body, &draft); err != nil {
		return fail("Pocket AI: " + err.Error())
	}
	if draft.ID == "" || draft.Status == "" { // an older Pocket AI makes a draft and waits for a person to send it
		return fail("Pocket AI is too old to write the steps in the background (it needs 0.150 or newer)")
	}
	if err := s.store.SetTestStepsDraft(ctx, is.ID, draft.ID); err != nil {
		return err
	}
	if draft.URL != "" && !strings.HasPrefix(draft.URL, "http") {
		draft.URL = sb.public + draft.URL
	}
	_ = s.store.SetTestStepsWaiting(ctx, is.ID, draft.ID, false, draft.URL)
	// among that person's conversations of the issue, as what it is
	_ = s.store.SaveThread(ctx, &store.IssueThread{IssueID: is.ID, UserID: u.ID, DraftID: draft.ID, Action: "Test steps", Cwd: shortCwd(cwd), URL: draft.URL, State: draft.Status})
	s.log.Info("test steps: writing", "issue", is.Identifier, "as", u.ID, "auto", auto, "mode", mode)
	s.watchTestSteps(is.ID)
	return nil
}

// ---------- the prompt ----------

const testStepsAsk = `Write the test steps for %[1]s: how someone who did not build it checks by hand that it works. %[2]s will follow them. They know the product as its users, not its code.

First find out what really changed. Read the ticket below, then its pull requests (gh pr view and gh pr diff, or git log and git diff after a git fetch) and the code of the screens it touches, so the steps name the pages, menus, buttons and fields exactly as the app shows them. Only read: do not change any files, do not switch branches, do not deploy, start or send anything.

Then write the steps:
- Plain words and short sentences, in the language the ticket is written in. No file, branch or function names and no other code words. Explain a term a user would not know.
- Each step is one thing to do and, after "→", what they should see when it works.
- Start from a place they can get to (a page, a menu), never from the middle.
- At most 12 steps. The main case first, then the one or two edge cases that matter.
- Say under "Before you start" where to test and what must be there: the environment and its address, the account or role, the feature flag that must be on, the data that must exist.
- What a user cannot see (work in the background, a data fix) goes under "Can't be checked by hand", with what was done about it instead. When nothing can be checked by hand, say that and why, and leave the steps out.
- When you could not find in the code that something works the way you describe, write "(please confirm)" after that step instead of guessing.

This runs in the background and nobody is watching: don't ask me anything and don't change anything anywhere (no files, comments, notes or tickets). Your last message must be the test steps alone, in Markdown, in exactly this shape:

## How to test %[1]s

**What changed:** one or two sentences in plain words.

**Before you start**
- …

**Steps**
1. Do this → you should see that.
2. …

**Also check**
- one to three things next to the change that must still work

**Can't be checked by hand**
- only when there is something; otherwise leave this part out`

// testStepsPrompt returns the conversation's title, its first message, the
// hidden context and the issue's files that go along.
func (s *Server) testStepsPrompt(ctx context.Context, is *store.Issue, u *store.User, tai *store.TeamAI, cwd, note string) (title, text, system string, files []map[string]any) {
	title = is.Identifier + " · Test steps"
	st := s.releaseSettingsOf(ctx, is.TeamID)
	who := "The team's testers"
	if names := s.personNames(ctx, st.Testers); len(names) > 0 {
		who = joinAnd(names)
	}
	var b strings.Builder
	fmt.Fprintf(&b, testStepsAsk, is.Identifier, who)
	b.WriteString("\n\n")
	if note != "" {
		b.WriteString("## Mind this (from the person who asked)\n" + note + "\n\n")
	}
	if had, err := s.store.GetTestSteps(ctx, is.ID); err == nil && strings.TrimSpace(had.Body) != "" {
		b.WriteString("## The steps it has now (write new ones; keep what is right in them)\n" + clip(had.Body, 8000) + "\n\n")
	}
	if where := s.testStepsWhere(ctx, st, is); len(where) > 0 {
		b.WriteString("## Where it is now\n- " + strings.Join(where, "\n- ") + "\n\n")
	}
	if g := strings.TrimSpace(s.store.GetTeamTestSteps(ctx, is.TeamID).Guide); g != "" {
		b.WriteString("## For every test in this team (the team's own note; use it under \"Before you start\")\n" + g + "\n\n")
	}
	if found := s.testStepsUITest(ctx, is); found != "" {
		b.WriteString("## What the automatic UI test of its branch found\n" + found + "\n\n")
	}
	a := s.accessFor(ctx, u.ID)
	b.WriteString("## The ticket\n\n" + buildRefText(s.issueRefText(ctx, is, a.ids(), true)) + "\n")
	if lines := s.latestComments(ctx, is.ID, 8, 1500); len(lines) > 0 {
		b.WriteString("\n## Latest comments\n- " + strings.Join(lines, "\n- ") + "\n")
	}
	// its screenshots and documents: often they show what was asked for
	var list []codeFile
	if atts, err := s.store.Attachments(ctx, is.ID, 0); err == nil {
		for _, att := range atts {
			if att.Kind == "file" {
				list = append(list, codeFile{Name: firstNonEmpty(att.FileName, att.Title), Mime: att.Mime, Att: att, Size: att.Size})
			}
		}
	}
	withinLimits(list)
	files = s.codeFilesPayload(is.Identifier, list, func(f *codeFile) ([]byte, error) { return s.readAttachment(ctx, &f.Att) })
	var sent []string
	for _, f := range list {
		if f.Sent {
			sent = append(sent, f.Name)
		}
	}
	if len(sent) > 0 {
		b.WriteString("\n## Attached files (sent with this message)\n- " + strings.Join(sent, "\n- ") + "\n")
	}
	text = strings.TrimSpace(b.String())

	var sys strings.Builder
	team := ""
	if t, err := s.store.GetTeam(ctx, is.TeamID); err == nil && t != nil {
		team = t.Name
	}
	fmt.Fprintf(&sys, "This conversation writes the test steps of issue %s (%q) in Pocket Projects (%s/issue/%s), team %s, working in %s. Pocket Projects started it in the background and reads your last message as the steps: nobody answers questions or approvals here, and nothing but reading is wanted.\n",
		is.Identifier, is.Title, strings.TrimRight(s.cfg.BaseURL, "/"), is.Identifier, team, cwd)
	if ins := strings.TrimSpace(tai.Instructions); ins != "" {
		sys.WriteString("\n## Team instructions\n" + ins + "\n")
	}
	if mem := strings.TrimSpace(tai.Memory); mem != "" {
		sys.WriteString("\n## Team memory — durable facts saved earlier\n" + mem + "\n")
	}
	return title, text, strings.TrimSpace(sys.String()), files
}

// personNames returns the people's names, in the order given.
func (s *Server) personNames(ctx context.Context, ids []int64) []string {
	var out []string
	for _, id := range ids {
		if u, err := s.store.GetUser(ctx, id); err == nil && u != nil {
			if n := firstNonEmpty(u.Name, u.Email); n != "" {
				out = append(out, n)
			}
		}
	}
	return out
}

// joinAnd: "Marie", "Marie and Heidi", "Marie, Heidi and Ben".
func joinAnd(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// latestComments are the issue's last comments, one line each.
func (s *Server) latestComments(ctx context.Context, issueID int64, n, max int) []string {
	comments, _ := s.store.Comments(ctx, issueID, 0)
	if len(comments) > n {
		comments = comments[len(comments)-n:]
	}
	names := map[int64]string{}
	var out []string
	for _, c := range comments {
		who := firstNonEmpty(c.SourceApp, "someone")
		if c.UserID != nil {
			if nm, ok := names[*c.UserID]; ok {
				who = nm
			} else if u, err := s.store.GetUser(ctx, *c.UserID); err == nil {
				who = firstNonEmpty(u.Name, u.Email)
				names[*c.UserID] = who
			}
		}
		out = append(out, fmt.Sprintf("%s (%s): %s", who, strings.SplitN(c.CreatedAt, "T", 2)[0], clip(oneLine(noImages(c.Body)), max)))
	}
	return out
}

// testStepsWhere says where the change is now: its state, whether it is live
// or on its way, and its feature flag per environment. That decides where a
// tester can see it.
func (s *Server) testStepsWhere(ctx context.Context, st releaseSettings, is *store.Issue) []string {
	var out []string
	if ws, err := s.store.GetState(ctx, is.StateID); err == nil {
		out = append(out, "State: "+ws.Name)
	}
	if !st.Enabled {
		return out
	}
	rows, err := s.shipRows(ctx, is.TeamID, is.ID)
	if err != nil || rows[is.ID] == nil {
		return out
	}
	x := rows[is.ID]
	if t, err := s.store.GetTeam(ctx, is.TeamID); err == nil && t != nil {
		if p := s.pendingOf(ctx, t, false); p != nil {
			_, ids := s.pendingMatched(ctx, t, p)
			var mine []int64
			for _, id := range ids {
				if rows[id] != nil {
					mine = append(mine, id)
				}
			}
			s.markNext(ctx, is.TeamID, rows, mine)
		}
	}
	day := func(p *string) string {
		if p == nil || len(*p) < 10 {
			return ""
		}
		return (*p)[:10]
	}
	switch {
	case x.ReleaseID != nil && x.Next:
		out = append(out, fmt.Sprintf("Live in production since %s (%s); more of it is merged on the development branch and goes out with the next release", x.Version, day(x.ReleasedAt)))
	case x.ReleaseID != nil:
		out = append(out, fmt.Sprintf("Live in production since %s (%s)", x.Version, day(x.ReleasedAt)))
	case x.Next:
		out = append(out, "Merged on the development branch; not in production yet (it goes out with the next release)")
	case x.PRs > 0:
		out = append(out, "Not found on the development branch or in a release yet")
	}
	if x.Flag != "" {
		line := "Feature flag: " + x.Flag
		if x.FlagState != nil {
			var envs []string
			for name, v := range x.FlagState.Envs {
				envs = append(envs, name+": "+v)
			}
			sort.Strings(envs)
			if len(envs) > 0 {
				line += " — " + strings.Join(envs, " · ")
			}
		}
		out = append(out, line+" (a tester sees the change only where the flag is on)")
	} else if x.FlagFrom == "none" || x.FlagFrom == "pr-none" {
		out = append(out, "Feature flag: none")
	}
	return out
}

// testStepsUITest is what the issue's newest finished UI test found, as a few lines.
func (s *Server) testStepsUITest(ctx context.Context, is *store.Issue) string {
	latest, err := s.store.LatestUITests(ctx, []int64{is.ID})
	if err != nil {
		return ""
	}
	t, ok := latest[is.ID]
	if !ok || t.Verdict() == "" || t.Verdict() == "skipped" {
		return ""
	}
	res := readUIResult(t.Result)
	var b strings.Builder
	b.WriteString("Outcome: " + outcomeWord(t.Verdict()))
	if t.Reason != "" {
		b.WriteString(" — " + t.Reason)
	}
	b.WriteString("\n")
	for i, l := range res.Summary {
		if l = mdLine(l, 300); l != "" && i < 8 {
			b.WriteString("- Changed: " + l + "\n")
		}
	}
	for i, c := range res.Criteria {
		if strings.TrimSpace(c.Text) == "" || i >= 20 {
			continue
		}
		mark := "not checked"
		switch c.Verdict {
		case "met":
			mark = "works"
		case "not_met":
			mark = "does NOT work"
		}
		l := "- Check: " + mdLine(c.Text, 300) + " (" + mark + ")"
		if n := mdLine(c.Notes, 200); n != "" {
			l += " — " + n
		}
		b.WriteString(l + "\n")
	}
	for i, sc := range res.Screens {
		if strings.TrimSpace(sc.Title) != "" && i < 12 {
			b.WriteString("- Screen it changed: " + mdLine(sc.Title, 120) + "\n")
		}
	}
	return strings.TrimSpace(b.String())
}

// ---------- reading the answer ----------

var (
	stepsHeadRe = regexp.MustCompile(`(?mi)^#{1,3}\s*how to test\b.*$`)
	stepsListRe = regexp.MustCompile(`(?m)^\s*1[.)]\s+\S`)
	stepsPartRe = regexp.MustCompile(`(?mi)^\*\*(what changed|before you start|steps|can't be checked by hand|can’t be checked by hand)`)
)

// stepsFromAnswer takes the steps out of Pocket AI's last message: what
// follows its "## How to test …" heading (the last one, when it wrote more
// than one). False when the message holds no steps.
func stepsFromAnswer(answer string) (string, bool) {
	answer = strings.TrimSpace(strings.ReplaceAll(answer, "\r\n", "\n"))
	body := answer
	if locs := stepsHeadRe.FindAllStringIndex(answer, -1); len(locs) > 0 {
		body = strings.TrimSpace(answer[locs[len(locs)-1][1]:])
	} else if !stepsListRe.MatchString(answer) && !stepsPartRe.MatchString(answer) {
		return "", false
	}
	body = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(body), "```"))
	if body == "" || (!stepsListRe.MatchString(body) && !stepsPartRe.MatchString(body)) {
		return "", false
	}
	return cutText(body, testStepsMax), true
}

// ---------- following a writing ----------

// stepsAnswer is what Pocket AI says about the conversation of a writing.
type stepsAnswer struct {
	Status string `json:"status"` // draft | idle | running | waiting | error
	URL    string `json:"url"`
	Answer string `json:"answer"`
}

// stepsVerdict reads an answer: "" = keep waiting, "done" (body holds the
// steps) or "failed" (why says it). age: how long the writing has taken.
func stepsVerdict(a stepsAnswer, age time.Duration) (verdict, body, why string) {
	switch a.Status {
	case "idle":
		if b, ok := stepsFromAnswer(a.Answer); ok {
			return "done", b, ""
		}
		if strings.TrimSpace(a.Answer) == "" && age < 2*time.Minute {
			return "", "", "" // just started: nothing said yet
		}
		if strings.TrimSpace(a.Answer) == "" {
			return "failed", "", "Pocket AI ended without an answer"
		}
		return "failed", "", "Pocket AI wrote no steps: " + clip(oneLine(a.Answer), 240)
	case "error":
		return "failed", "", "Pocket AI stopped with an error; its conversation says why"
	}
	if age > testStepsFor {
		if a.Status == "waiting" {
			return "failed", "", "Pocket AI waited for an answer in its conversation and nobody gave one"
		}
		return "failed", "", "Pocket AI took too long"
	}
	return "", "", ""
}

// watchTestSteps follows a writing until it ends (one watcher per issue).
func (s *Server) watchTestSteps(issueID int64) {
	if _, busy := s.stepsWatching.LoadOrStore(issueID, true); busy {
		return
	}
	go func() {
		defer s.stepsWatching.Delete(issueID)
		ctx := s.bg
		for {
			t, err := s.store.GetTestSteps(ctx, issueID)
			if err != nil || t.State != "writing" {
				return
			}
			if s.stepTestSteps(ctx, t) {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(s.stepsPoll):
			}
		}
	}()
}

// stepTestSteps asks once how a writing goes and ends it when it is over.
// True when there is nothing left to follow.
func (s *Server) stepTestSteps(ctx context.Context, t *store.TestSteps) bool {
	age := time.Duration(0)
	if t.StartedAt != nil {
		if at := store.ParseTime(*t.StartedAt); !at.IsZero() {
			age = stepsNow().Sub(at)
		}
	}
	end := func(why string) bool {
		if ok, _ := s.store.FailTestSteps(ctx, t.IssueID, t.DraftID, clip(why, 400)); ok {
			s.testStepsChanged(ctx, t.IssueID)
			s.log.Warn("test steps: not written", "issue_id", t.IssueID, "why", why)
		}
		return true
	}
	if t.DraftID == "" { // claimed, and the conversation never started (the server stopped in between)
		if age > 3*time.Minute {
			return end("Pocket AI did not start")
		}
		return false
	}
	if t.RunAs == nil {
		return end("the person whose Pocket AI wrote them is gone")
	}
	u, err := s.store.GetUser(ctx, *t.RunAs)
	if err != nil {
		return end("the person whose Pocket AI wrote them is gone")
	}
	var a stepsAnswer
	sb, err := s.siblingFor(ctx, u, aiApp)
	if err == nil {
		err = sb.call(ctx, http.MethodGet, "/api/v1/link/drafts/"+url.PathEscape(t.DraftID)+"/answer", nil, &a)
	}
	if err != nil {
		if m := aiAnswered.FindStringSubmatch(err.Error()); m != nil && m[1] == "404" {
			return end("its conversation in Pocket AI was deleted")
		}
		if age > testStepsFor {
			return end("Pocket AI could not be reached: " + err.Error())
		}
		return false // not reachable right now: asked again
	}
	// it asked for an OK and stands still: the issue says so (a person can
	// give it in the conversation); by itself there is nobody to ask
	if waits := a.Status == "waiting"; waits != (t.WaitingSince != nil) {
		if err := s.store.SetTestStepsWaiting(ctx, t.IssueID, t.DraftID, waits, ""); err == nil {
			s.testStepsChanged(ctx, t.IssueID)
		}
	} else if waits && t.Auto {
		if at := store.ParseTime(*t.WaitingSince); !at.IsZero() && stepsNow().Sub(at) > testStepsWait {
			s.dropStepsThread(ctx, t)
			return end("Pocket AI asked for an OK in its conversation and nobody was there to give it")
		}
	}
	verdict, body, why := stepsVerdict(a, age)
	switch verdict {
	case "failed":
		if t.Auto {
			s.dropStepsThread(ctx, t)
		}
		return end(why)
	case "done":
		won, err := s.store.FinishTestSteps(ctx, t.IssueID, t.DraftID, body)
		if err != nil {
			s.log.Warn("test steps: save", "issue_id", t.IssueID, "err", err)
			return false
		}
		if won {
			_ = s.store.AddHistory(ctx, store.History{IssueID: &t.IssueID, ActorApp: "ai", Field: "test_steps", ToValue: "written", ToLabel: "Test steps written"})
			s.testStepsChanged(ctx, t.IssueID)
			if th, err := s.store.FindThread(ctx, t.IssueID, u.ID, t.DraftID); err == nil {
				th.State = "idle"
				_ = s.store.SaveThread(ctx, th)
			}
			if t.Auto { // nobody asked for that conversation: it would only pile up with the person it ran as
				if err := sb.call(ctx, http.MethodDelete, "/api/v1/link/threads/"+url.PathEscape(t.DraftID), nil, nil); err == nil {
					if th, err := s.store.FindThread(ctx, t.IssueID, u.ID, t.DraftID); err == nil {
						_ = s.store.DeleteThread(ctx, th.ID)
					}
				}
			}
			s.log.Info("test steps: written", "issue_id", t.IssueID, "bytes", len(body))
		}
		return true
	}
	return false
}

// dropStepsThread ends the conversation of a writing nobody waits for any
// more, in Pocket AI and among the issue's conversations.
func (s *Server) dropStepsThread(ctx context.Context, t *store.TestSteps) {
	if t.DraftID == "" || t.RunAs == nil {
		return
	}
	u, err := s.store.GetUser(ctx, *t.RunAs)
	if err != nil {
		return
	}
	sb, err := s.siblingFor(ctx, u, aiApp)
	if err != nil {
		return
	}
	if err := sb.call(ctx, http.MethodDelete, "/api/v1/link/threads/"+url.PathEscape(t.DraftID), nil, nil); err != nil {
		return
	}
	if th, err := s.store.FindThread(ctx, t.IssueID, u.ID, t.DraftID); err == nil {
		_ = s.store.DeleteThread(ctx, th.ID)
	}
}

// testStepsChanged tells the open pages that an issue's steps changed.
func (s *Server) testStepsChanged(ctx context.Context, issueID int64) {
	var teamID int64
	if err := s.store.DB.QueryRowContext(ctx, `SELECT team_id FROM issues WHERE id = ?`, issueID).Scan(&teamID); err == nil {
		s.send(ctx, change{Kind: "issue", TeamIDs: []int64{teamID}, IDs: []int64{issueID}})
	}
}

// resumeTestSteps follows the writings that were under way when the server stopped.
func (s *Server) resumeTestSteps(ctx context.Context) {
	list, err := s.store.WritingTestSteps(ctx)
	if err != nil {
		s.log.Warn("test steps: resume", "err", err)
		return
	}
	for _, t := range list {
		s.watchTestSteps(t.IssueID)
	}
}

// ---------- by themselves ----------

// testStepsJob runs every minute: for the teams that switched it on, it has
// the steps written of the issues that wait for a user test and have none.
// Two at a time per team; a try that failed waits half an hour, three tries
// at most.
func (s *Server) testStepsJob(ctx context.Context, now time.Time) {
	teams, err := s.store.TeamsWritingTestSteps(ctx)
	if err != nil {
		return
	}
	for _, teamID := range teams {
		st := s.releaseSettingsOf(ctx, teamID)
		if !st.Enabled || !st.userTesting() {
			continue
		}
		room := testStepsAtOnce - s.store.TeamTestStepsWriting(ctx, teamID)
		if room <= 0 {
			continue
		}
		for _, id := range s.testStepsWanted(ctx, teamID, st, now) {
			if room == 0 {
				break
			}
			is, err := s.store.GetIssue(ctx, id, 0)
			if err != nil || is.DeletedAt != nil {
				continue
			}
			if err := s.writeTestSteps(ctx, is, 0, "", true); err != nil {
				s.log.Info("test steps: not written by itself", "issue", is.Identifier, "why", err.Error())
				continue
			}
			room--
		}
	}
}

// testStepsWanted lists the team's issues that should get steps by
// themselves now, the longest waiting first: those waiting for a user test
// (or a done part of one that does), without steps, and not tried lately.
func (s *Server) testStepsWanted(ctx context.Context, teamID int64, st releaseSettings, now time.Time) []int64 {
	rows, err := s.shipRows(ctx, teamID, 0)
	if err != nil {
		return nil
	}
	type cand struct {
		id    int64
		since string
	}
	var list []cand
	for _, x := range rows {
		if x.isEpic || x.SubTotal > 0 {
			continue // tested through its parts: they get the steps
		}
		ti := s.testInfo(st, x)
		if ti == nil && x.ParentID != nil && x.StateType == "completed" && x.UserTestedAt == nil {
			ti = s.testInfo(st, rows[*x.ParentID]) // a done part of an issue the testers have
		}
		if ti != nil {
			list = append(list, cand{x.ID, ti.Since})
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].since != list[j].since {
			return list[i].since < list[j].since
		}
		return list[i].id < list[j].id
	})
	ids := make([]int64, len(list))
	for i, c := range list {
		ids[i] = c.id
	}
	have, err := s.store.TestStepsOf(ctx, ids)
	if err != nil {
		return nil
	}
	var out []int64
	for _, id := range ids {
		b, ok := have[id]
		switch {
		case !ok:
			out = append(out, id)
		case b.State == "failed" && b.Tries < testStepsTries:
			if at := store.ParseTime(b.StartedAt); at.IsZero() || now.Sub(at) >= testStepsRetry {
				out = append(out, id)
			}
		}
	}
	return out
}

// fillTestSteps says on each Releases row where its steps stand.
func (s *Server) fillTestSteps(ctx context.Context, rows map[int64]*shipRow) {
	ids := make([]int64, 0, len(rows))
	for id := range rows {
		ids = append(ids, id)
	}
	have, err := s.store.TestStepsOf(ctx, ids)
	if err != nil {
		return
	}
	for id, b := range have {
		rows[id].TestSteps = b.State
	}
}
