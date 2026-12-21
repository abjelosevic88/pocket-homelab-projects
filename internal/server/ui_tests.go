package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// UI tests of an issue's branch, remembered on the issue. Pocket AI runs the
// test on the team's test machine (deploy.go starts it); here each run gets a
// row when it starts and its result when it finishes: an Activity entry, one
// comment with what was found (a team can switch that off) and a report anyone
// who may read the issue can open (ui_test_report.go). Finishing never waits
// for a browser: a watcher on the server follows every open run.

func (s *Server) uiTestRoutes(r chi.Router) {
	r.Get("/issues/{ref}/deploy/{id}/report", s.handleUITestReport)
	r.Get("/teams/{ref}/ui-test", s.handleTeamUITests)
	r.Put("/teams/{ref}/ui-test", s.handlePutTeamUITests)
}

// aiDeploy is the part of one of Pocket AI's deploys read here.
type aiDeploy struct {
	ID         int64           `json:"id"`
	Branch     string          `json:"branch"`
	SHA        string          `json:"sha"`
	Ref        string          `json:"ref"`
	Status     string          `json:"status"` // running | ok | failed
	Error      string          `json:"error"`
	URL        string          `json:"url"`
	Test       bool            `json:"test"`
	Outcome    string          `json:"outcome"` // passed | look | failed | skipped ("" from an older Pocket AI)
	Result     json.RawMessage `json:"result"`
	StartedAt  string          `json:"started_at"`
	FinishedAt string          `json:"finished_at"`
}

// deployOf reads a deploy out of Pocket AI's answer (nil when it is none).
func deployOf(v any) *aiDeploy {
	m, ok := v.(map[string]any)
	if !ok {
		return nil
	}
	b, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	var d aiDeploy
	if json.Unmarshal(b, &d) != nil || d.ID <= 0 {
		return nil
	}
	return &d
}

// uiResult is what a UI test found (Pocket AI's result; every part is optional).
type uiResult struct {
	Outcome  string   `json:"outcome"`
	Label    string   `json:"label"`
	Reason   string   `json:"reason"`
	Summary  []string `json:"summary"`
	Criteria []struct {
		Text    string `json:"text"`
		Verdict string `json:"verdict"` // met | not_met | unchecked
		Notes   string `json:"notes"`
	} `json:"criteria"`
	Screens []struct {
		Title   string `json:"title"`
		Verdict string `json:"verdict"` // ok | problem | unsure
		Notes   string `json:"notes"`
	} `json:"screens"`
	Unexpected []string `json:"unexpected"`
	Headline   string   `json:"headline"`
	Look       []string `json:"look"`        // what a person should look at ("Needs a look")
	NotCovered []string `json:"not_covered"` // what the test could not show
}

// uiResultMax: a result larger than this is not kept (the report has it all).
const uiResultMax = 256 << 10

// readUIResult reads a result part by part, so one part of an unexpected
// shape does not lose the others.
func readUIResult(raw json.RawMessage) uiResult {
	var out uiResult
	var parts map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &parts) != nil {
		return out
	}
	_ = json.Unmarshal(parts["outcome"], &out.Outcome)
	_ = json.Unmarshal(parts["label"], &out.Label)
	_ = json.Unmarshal(parts["reason"], &out.Reason)
	_ = json.Unmarshal(parts["summary"], &out.Summary)
	_ = json.Unmarshal(parts["criteria"], &out.Criteria)
	_ = json.Unmarshal(parts["screens"], &out.Screens)
	_ = json.Unmarshal(parts["unexpected"], &out.Unexpected)
	_ = json.Unmarshal(parts["headline"], &out.Headline)
	_ = json.Unmarshal(parts["look"], &out.Look)
	_ = json.Unmarshal(parts["not_covered"], &out.NotCovered)
	return out
}

func knownOutcome(v string) string {
	switch v {
	case "passed", "look", "failed", "skipped":
		return v
	}
	return ""
}

// outcomeWord is the short name of an outcome ("Needs a look").
func outcomeWord(verdict string) string {
	switch verdict {
	case "passed":
		return "Passed"
	case "look":
		return "Needs a look"
	case "skipped":
		return "Not run"
	}
	return "Failed"
}

// uiTestLabel is the Activity entry of a finished run.
func uiTestLabel(t *store.UITest) string {
	verdict := t.Verdict()
	if t.Auto && verdict == "skipped" {
		return "UI test not run by itself: needs a deploy — start it from the issue"
	}
	word := map[string]string{"passed": "passed", "look": "needs a look", "skipped": "not run"}[verdict]
	if word == "" {
		word = "failed"
	}
	return "UI test " + word + " · " + t.Branch
}

// mdLine makes a text of the test one plain line of a comment: no line
// breaks, not endless, and an "@name" in it tells nobody.
func mdLine(s string, max int) string {
	s = oneLine(s)
	if r := []rune(s); len(r) > max {
		s = string(r[:max-1]) + "…"
	}
	return strings.ReplaceAll(s, "@", "@​")
}

// uiTestComment writes a finished run as the comment on its issue.
func uiTestComment(t *store.UITest, reportURL string) string {
	res := readUIResult(t.Result)
	verdict := t.Verdict()
	var b strings.Builder
	b.WriteString("**UI test: " + mdLine(firstNonEmpty(t.Label, outcomeWord(verdict)), 60) + "**")
	if t.Branch != "" {
		b.WriteString(" · `" + strings.ReplaceAll(t.Branch, "`", "") + "`")
	}
	if len(t.SHA) >= 7 {
		b.WriteString(" · " + t.SHA[:7])
	}
	b.WriteString("\n")
	if t.Reason != "" {
		b.WriteString("\n" + mdLine(t.Reason, 500) + "\n")
	}
	list := func(title string, lines []string) {
		if len(lines) == 0 {
			return
		}
		b.WriteString("\n**" + title + "**\n")
		for _, l := range lines {
			b.WriteString("- " + l + "\n")
		}
	}
	var lines []string
	if h := mdLine(res.Headline, 400); h != "" && !strings.Contains(t.Reason, res.Headline) {
		b.WriteString("\n" + h + "\n")
	}
	for i, l := range res.Look {
		if l = mdLine(l, 400); l != "" && i < 12 {
			lines = append(lines, l)
		}
	}
	list("To look at", lines)
	lines = nil
	for i, l := range res.Summary {
		if l = mdLine(l, 300); l != "" && i < 8 {
			lines = append(lines, l)
		}
	}
	list("What changed", lines)
	lines = nil
	for i, c := range res.Criteria {
		if strings.TrimSpace(c.Text) == "" {
			continue
		}
		if i == 30 {
			lines = append(lines, "…and more in the report")
			break
		}
		mark := "?"
		switch c.Verdict {
		case "met":
			mark = "✓"
		case "not_met":
			mark = "✗"
		}
		l := mark + " " + mdLine(c.Text, 300)
		if n := mdLine(c.Notes, 300); n != "" {
			l += " — " + n
		}
		lines = append(lines, l)
	}
	list("Checks (✓ met · ✗ not met · ? not checked)", lines)
	lines = nil
	for _, sc := range res.Screens {
		if sc.Verdict == "ok" || sc.Verdict == "" || strings.TrimSpace(sc.Title) == "" {
			continue
		}
		if len(lines) == 20 {
			lines = append(lines, "…and more in the report")
			break
		}
		l := mdLine(sc.Title, 120)
		if sc.Verdict == "problem" {
			l += " (problem)"
		} else {
			l += " (not sure)"
		}
		if n := mdLine(sc.Notes, 300); n != "" {
			l += ": " + n
		}
		lines = append(lines, l)
	}
	list("Screens to look at", lines)
	lines = nil
	for i, l := range res.Unexpected {
		if l = mdLine(l, 300); l != "" && i < 20 {
			lines = append(lines, l)
		}
	}
	list("Unexpected changes", lines)
	lines = nil
	for i, l := range res.NotCovered {
		if l = mdLine(l, 300); l != "" && i < 6 {
			lines = append(lines, l)
		}
	}
	list("Not shown by the test", lines)
	if reportURL != "" {
		b.WriteString("\n[Open the report](" + reportURL + ")\n")
	}
	return strings.TrimSpace(b.String())
}

// reportURL is the report of a run for a signed-in person: it never expires
// (each opening gets a fresh pass, ui_test_report.go).
func (s *Server) reportURL(ident string, deployID int64) string {
	return s.cfg.BaseURL + "/api/v1/issues/" + ident + "/deploy/" + strconv.FormatInt(deployID, 10) + "/report"
}

// ---------- a run starts and finishes ----------

// uiTestStarted records a run Pocket AI just started and follows it.
func (s *Server) uiTestStarted(ctx context.Context, is *store.Issue, d *aiDeploy, by int64, auto bool) *store.UITest {
	if d == nil || d.ID <= 0 {
		return nil
	}
	t, err := s.store.AddUITest(ctx, &store.UITest{IssueID: is.ID, DeployID: d.ID, Branch: d.Branch, SHA: d.SHA, StartedBy: ptr(by), StartedAt: validTime(d.StartedAt), Auto: auto})
	if err != nil {
		s.log.Warn("ui test: record", "issue", is.Identifier, "deploy", d.ID, "err", err)
		return nil
	}
	s.watchUITest(t.ID)
	return t
}

// validTime keeps a timestamp Pocket AI gave when it reads as one ("" otherwise).
func validTime(v string) string {
	if t := store.ParseTime(v); !t.IsZero() {
		return t.UTC().Format(time.RFC3339Nano)
	}
	return ""
}

// settleUITest fills a run in once Pocket AI says it finished, and tells the
// issue: an Activity entry, the comment, a live change. Safe to call from
// anywhere, any number of times: only the first caller does it.
func (s *Server) settleUITest(ctx context.Context, t *store.UITest, d *aiDeploy) bool {
	if t == nil || d == nil || t.FinishedAt != nil || d.Status == "" || d.Status == "running" {
		return false
	}
	res := readUIResult(d.Result)
	t.Status = "failed"
	if d.Status == "ok" {
		t.Status = "ok"
	}
	t.Outcome = knownOutcome(firstNonEmpty(d.Outcome, res.Outcome))
	t.Label = mdPlain(res.Label, 60)
	t.Reason = mdPlain(res.Reason, 500)
	if t.Reason == "" && t.Verdict() != "passed" {
		t.Reason = mdPlain(d.Error, 500)
	}
	t.Result = nil
	if len(d.Result) > 0 && len(d.Result) <= uiResultMax && json.Valid(d.Result) && strings.HasPrefix(strings.TrimSpace(string(d.Result)), "{") {
		t.Result = d.Result
	}
	t.URL = ""
	if strings.HasPrefix(d.URL, "https://") || strings.HasPrefix(d.URL, "http://") {
		t.URL = d.URL
	}
	if d.SHA != "" {
		t.SHA = d.SHA
	}
	if at := validTime(d.FinishedAt); at != "" {
		t.FinishedAt = &at
	}
	won, err := s.store.FinishUITest(ctx, t)
	if err != nil {
		s.log.Warn("ui test: finish", "id", t.ID, "err", err)
		return false
	}
	if !won {
		return false
	}
	is, err := s.store.GetIssue(ctx, t.IssueID, 0)
	if err != nil {
		return true
	}
	from := ""
	if t.Auto {
		from = "auto"
	}
	_ = s.store.AddHistory(ctx, store.History{IssueID: &is.ID, ActorApp: "ai", Field: "ui_test", FromValue: from, FromLabel: t.Branch, ToValue: t.Verdict(), ToLabel: uiTestLabel(t)})
	// a run that started by itself and ran nothing (it needed a deploy) is not worth a comment
	if s.store.GetTeamUITests(ctx, is.TeamID).Comment && is.DeletedAt == nil && !(t.Auto && t.Verdict() == "skipped") {
		link := s.reportURL(is.Identifier, t.DeployID)
		if t.Verdict() == "skipped" && t.URL == "" {
			link = "" // nothing ran: no report
		}
		who := actor{app: "ai", name: "Pocket AI", base: s.cfg.BaseURL}
		if !t.Auto && t.StartedBy != nil {
			who.quiet = *t.StartedBy // their own run: they watched it finish
		}
		if c, err := s.addComment(ctx, who, is, uiTestComment(t, link), 0); err != nil {
			s.log.Warn("ui test: comment", "issue", is.Identifier, "err", err)
		} else {
			t.CommentID = &c.ID
			_ = s.store.SetUITestComment(ctx, t.ID, c.ID)
		}
	}
	s.send(ctx, change{Kind: "issue", TeamIDs: []int64{is.TeamID}, IDs: []int64{is.ID}})
	return true
}

// mdPlain is a short text of the test kept as plain words.
func mdPlain(s string, max int) string {
	s = oneLine(s)
	if r := []rune(s); len(r) > max {
		s = string(r[:max-1]) + "…"
	}
	return s
}

// ---------- the watcher ----------

// uiTestPoll is how often an open run is asked for (Server.uiPoll; tests ask
// faster); uiTestWatchFor is how long (a UI test of a big change takes a
// while, a stuck one is let go).
const (
	uiTestPoll     = 5 * time.Second
	uiTestWatchFor = 150 * time.Minute
)

// uiTestUser is the person a run is asked for in Pocket AI: who started it,
// else the box's owner.
func (s *Server) uiTestUser(ctx context.Context, t *store.UITest) (*store.User, error) {
	if t.StartedBy != nil {
		if u, err := s.store.GetUser(ctx, *t.StartedBy); err == nil {
			return u, nil
		}
	}
	return s.store.GetUser(ctx, s.store.OwnerID(ctx))
}

// uiTestDeploy asks Pocket AI for a run as it is now.
func (s *Server) uiTestDeploy(ctx context.Context, t *store.UITest) (*aiDeploy, error) {
	u, err := s.uiTestUser(ctx, t)
	if err != nil {
		return nil, err
	}
	sb, err := s.siblingFor(ctx, u, aiApp)
	if err != nil {
		return nil, err
	}
	var d aiDeploy
	if err := sb.call(ctx, http.MethodGet, "/api/v1/link/deploys/"+strconv.FormatInt(t.DeployID, 10), nil, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// watchUITest follows an open run until it finishes (one watcher per run). A
// run past its time is asked once more and then let go: it is still settled
// when someone opens the issue and Pocket AI has its result.
func (s *Server) watchUITest(id int64) {
	if _, busy := s.uiWatching.LoadOrStore(id, true); busy {
		return
	}
	go func() {
		defer s.uiWatching.Delete(id)
		ctx := s.bg
		for {
			t, err := s.store.GetUITest(ctx, id)
			if err != nil || t.FinishedAt != nil {
				return
			}
			d, err := s.uiTestDeploy(ctx, t)
			if err == nil && d.Status != "running" && d.Status != "" {
				s.settleUITest(ctx, t, d)
				return
			}
			if started := store.ParseTime(t.StartedAt); started.IsZero() || time.Since(started) > uiTestWatchFor {
				if err != nil {
					s.log.Warn("ui test: gave up following a run", "id", id, "deploy", t.DeployID, "err", err)
				}
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(s.uiPoll):
			}
		}
	}()
}

// resumeUITests follows the runs that were open when the server stopped.
func (s *Server) resumeUITests(ctx context.Context) {
	open, err := s.store.OpenUITests(ctx)
	if err != nil {
		s.log.Warn("ui tests: resume", "err", err)
		return
	}
	for _, t := range open {
		s.watchUITest(t.ID)
	}
}

// uiTestSeen settles (or adopts) a run that an answer of Pocket AI shows for
// the issue: a finished one still open here is filled in right away, and a
// test of this issue started somewhere else (Pocket AI itself, a tool) gets
// its row when it is fresh.
func (s *Server) uiTestSeen(ctx context.Context, is *store.Issue, d *aiDeploy) {
	if d == nil || d.ID <= 0 {
		return
	}
	t, err := s.store.UITestOfDeploy(ctx, is.ID, d.ID)
	if err != nil {
		if !d.Test || !strings.EqualFold(d.Ref, is.Identifier) {
			return
		}
		at := store.ParseTime(firstNonEmpty(d.FinishedAt, d.StartedAt))
		if d.Status != "running" && (at.IsZero() || time.Since(at) > time.Hour) {
			return // an old run from before: left alone
		}
		if t, err = s.store.AddUITest(ctx, &store.UITest{IssueID: is.ID, DeployID: d.ID, Branch: d.Branch, SHA: d.SHA, StartedAt: validTime(d.StartedAt)}); err != nil {
			return
		}
	}
	if t.FinishedAt != nil {
		return
	}
	if d.Status == "running" || d.Status == "" {
		s.watchUITest(t.ID)
		return
	}
	s.settleUITest(ctx, t, d)
}

// ---------- on the issue ----------

// uiTestView is a run as the issue page gets it.
type uiTestView struct {
	*store.UITest
	Verdict   string `json:"verdict"`    // the outcome in effect ("" while it runs)
	ReportURL string `json:"report_url"` // for a signed-in person; "" while it runs
}

func (s *Server) uiTestView(is *store.Issue, t *store.UITest) *uiTestView {
	v := &uiTestView{UITest: t, Verdict: t.Verdict()}
	if t.FinishedAt != nil {
		v.ReportURL = s.reportURL(is.Identifier, t.DeployID)
	}
	return v
}

// addUITests puts the issue's UI tests into its deploy answer: ui_test (the
// newest, with what it found) and ui_tests (the last ten, newest first,
// without the details). Runs still open here are followed again.
func (s *Server) addUITests(ctx context.Context, is *store.Issue, out map[string]any) {
	s.uiTestSeen(ctx, is, deployOf(out["latest"]))
	s.uiTestSeen(ctx, is, deployOf(out["current"]))
	list, err := s.store.IssueUITests(ctx, is.ID, 10)
	if err != nil {
		return
	}
	views := make([]*uiTestView, 0, len(list))
	for i := range list {
		t := &list[i]
		if t.FinishedAt == nil {
			s.watchUITest(t.ID)
		}
		v := s.uiTestView(is, t)
		if i == 0 {
			out["ui_test"] = v
			brief := *t
			brief.Result = nil
			v = s.uiTestView(is, &brief)
		} else {
			t.Result = nil
		}
		views = append(views, v)
	}
	if len(views) == 0 {
		out["ui_test"] = nil
	}
	out["ui_tests"] = views
}

// ---------- the team's choices ----------

func (s *Server) handleTeamUITests(w http.ResponseWriter, r *http.Request) {
	t, err := s.loadTeam(r, s.accessOf(r), chi.URLParam(r, "ref"), needRead)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	writeJSON(w, http.StatusOK, s.store.GetTeamUITests(r.Context(), t.ID))
}

// handlePutTeamUITests: a team admin switches the comment. The automatic run
// can only be switched off: it ran on one person's Pocket AI subscription for
// every pull request of the team (gone in 0.73.4).
func (s *Server) handlePutTeamUITests(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Comment *bool `json:"comment"`
		Auto    *bool `json:"auto"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	t, err := s.loadTeam(r, s.accessOf(r), chi.URLParam(r, "ref"), needAdmin)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	st := s.store.GetTeamUITests(r.Context(), t.ID)
	if in.Comment != nil {
		st.Comment = *in.Comment
	}
	if in.Auto != nil {
		if *in.Auto {
			writeErr(w, http.StatusBadRequest, "UI tests no longer run by themselves: they would run on one person's Pocket AI subscription for the whole team, and a subscription is for its owner's own use. Start each UI test from the issue.")
			return
		}
		st.Auto, st.AutoBy = false, nil
	}
	if err := s.store.SaveTeamUITests(r.Context(), t.ID, st); err != nil {
		s.fail(w, err, "ui test settings")
		return
	}
	writeJSON(w, http.StatusOK, s.store.GetTeamUITests(r.Context(), t.ID))
}

// ---------- releases and epics ----------

// uiTestBrief is an issue's newest finished UI test on a Releases row.
type uiTestBrief struct {
	DeployID   int64  `json:"deploy_id"`
	Outcome    string `json:"outcome"` // passed | look | failed | skipped
	Label      string `json:"label"`
	Reason     string `json:"reason"`
	Branch     string `json:"branch"`
	FinishedAt string `json:"finished_at"`
}

// fillUITests puts each row's newest finished UI test on it.
func (s *Server) fillUITests(ctx context.Context, rows map[int64]*shipRow) {
	ids := make([]int64, 0, len(rows))
	for id := range rows {
		ids = append(ids, id)
	}
	latest, err := s.store.LatestUITests(ctx, ids)
	if err != nil {
		return
	}
	for id, t := range latest {
		b := &uiTestBrief{DeployID: t.DeployID, Outcome: t.Verdict(), Label: firstNonEmpty(t.Label, outcomeWord(t.Verdict())), Reason: t.Reason, Branch: t.Branch}
		if t.FinishedAt != nil {
			b.FinishedAt = *t.FinishedAt
		}
		rows[id].UITest = b
	}
}
