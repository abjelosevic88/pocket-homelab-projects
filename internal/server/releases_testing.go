package server

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// User testing: once the engineer ticked Tested, the team's user testers have
// a few days (7 by default) to test it themselves and tick User tested. The
// Releases tab lists what waits for them ("To test", the longest waiting
// first, with "day 6 of 7"); the day before the days run out every tester gets
// a reminder in the inbox (pushed like the other reminders), and each tester
// gets one line a day at their digest time while anything waits.
//
// The Releases data is also readable for Pocket AI (GET
// /teams/{ref}/releases/ai): what is ready to announce, the next push, what
// to test and by when, what is behind a flag that is off, and the flags.

func init() {
	extraRoutes = append(extraRoutes, func(s *Server, r chi.Router) {
		r.Get("/teams/{ref}/releases/ai", s.handleReleasesAI)
	})
}

// testInfo: how long an issue has waited for its user test.
type testInfo struct {
	Since string `json:"since"`  // when the engineer tested it (handed over, not tested yet: the hand-over)
	Day   int    `json:"day"`    // day 1 = the day it was tested
	Days  int    `json:"days"`   // the team's testing days
	DueBy string `json:"due_by"` // the last day to test it (YYYY-MM-DD)
	Soon  bool   `json:"soon"`   // the last day or the one before
	Late  bool   `json:"late"`   // the days ran out
	// NotStarted: handed over to the testers before the engineer's test. The
	// testers can test it already, but its days only start at the engineer's test.
	NotStarted bool `json:"not_started,omitempty"`
}

// due: its days are counting and it is the last day or the one before, or later.
func (t *testInfo) due() bool { return t != nil && !t.NotStarted && t.Day >= t.Days-1 }

// testNow is the clock for testing days (tests set it).
var testNow = time.Now

// testInfo answers nil unless the issue waits for a user test: the team tests
// with users, the engineer tested it or it was handed over to the testers (or
// its epic was), no user tester did, users weren't told.
func (s *Server) testInfo(st releaseSettings, x *shipRow) *testInfo {
	if x == nil || !st.userTesting() || (x.TestedAt == nil && x.HandedOverAt == nil) || x.UserTestedAt != nil || x.ToldAt != nil || x.isEpic || x.NoUserTest || (x.NoRelease && x.ReleaseID == nil) {
		return nil
	}
	if x.TestedAt == nil && x.StateType != "completed" && x.SubTotal == 0 {
		return nil // handed over (with its epic) but not built yet: nothing to test
	}
	if x.TestedAt == nil { // handed over, the engineer hasn't tested it: no days counted yet
		return &testInfo{Since: *x.HandedOverAt, Days: st.TestDays, NotStarted: true}
	}
	since := x.TestedAt
	at, err := time.Parse(time.RFC3339Nano, *since)
	if err != nil {
		return nil
	}
	loc := time.Local
	if l, err := time.LoadLocation(s.cfg.Timezone); err == nil && s.cfg.Timezone != "" {
		loc = l
	}
	start := at.In(loc)
	day0 := time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, loc)
	now := testNow().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	day := int(today.Sub(day0).Hours()/24+0.5) + 1
	days := st.TestDays
	return &testInfo{Since: *since, Day: day, Days: days, DueBy: day0.AddDate(0, 0, days-1).Format("2006-01-02"),
		Soon: day >= days-1 && day <= days, Late: day > days}
}

// words: "day 3 of 7, test by 2026-12-20", or that the days wait for the engineer's test.
func (t *testInfo) words() string {
	if t.NotStarted {
		return fmt.Sprintf("handed over early: its %d days start when an engineer marks it tested", t.Days)
	}
	return fmt.Sprintf("day %d of %d, test by %s", t.Day, t.Days, t.DueBy)
}

// testReminderJob reminds the user testers: once per issue the day before its
// testing days run out, and once a day (at their digest time) of all that waits.
func (s *Server) testReminderJob(ctx context.Context, now time.Time) {
	rows, err := s.store.DB.QueryContext(ctx, `SELECT team_id FROM team_releases WHERE enabled = 1 AND testers != '[]'`)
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
		t, err := s.store.GetTeam(ctx, id)
		if err != nil || t == nil || t.ArchivedAt != nil {
			continue
		}
		s.remindTesters(ctx, t, now)
	}
}

func (s *Server) remindTesters(ctx context.Context, t *store.Team, now time.Time) {
	st := s.releaseSettingsOf(ctx, t.ID)
	if !st.userTesting() {
		return
	}
	ship, err := s.shipRows(ctx, t.ID, 0)
	if err != nil {
		return
	}
	var waiting []*shipRow
	for _, x := range ship {
		if x.ParentID == nil && s.testInfo(st, x) != nil {
			waiting = append(waiting, x)
		}
	}
	sort.Slice(waiting, func(i, j int) bool { return s.testInfo(st, waiting[i]).Since < s.testInfo(st, waiting[j]).Since })
	base := strings.TrimRight(s.cfg.BaseURL, "/")
	page := base + "/team/" + t.Key + "/releases?view=test"
	// the day before the days run out (or later, when it was missed): once per issue
	for _, x := range waiting {
		ti := s.testInfo(st, x)
		if x.reminded || !ti.due() {
			continue
		}
		res, err := s.store.DB.ExecContext(ctx, `UPDATE issue_ship SET test_reminded_at = ? WHERE issue_id = ? AND test_reminded_at IS NULL`, store.Now(), x.ID)
		if err != nil {
			continue
		}
		if n, _ := res.RowsAffected(); n == 0 {
			continue
		}
		what := fmt.Sprintf("Test %s by tomorrow (day %d of %d)", x.Identifier, ti.Day, ti.Days)
		switch {
		case ti.Day == ti.Days:
			what = fmt.Sprintf("Test %s today: its last testing day", x.Identifier)
		case ti.Late:
			what = fmt.Sprintf("%s waits for its user test: the %d days ran out", x.Identifier, ti.Days)
		}
		id, team := x.ID, t.ID
		for _, uid := range st.Testers {
			s.notifyPerson(ctx, store.Notification{UserID: uid, Kind: "to_test", IssueID: &id, TeamID: &team, ActorApp: "system",
				Title: what, Body: x.Title}, base+"/issue/"+x.Identifier)
		}
	}
	if len(waiting) == 0 {
		return
	}
	// one line a day per tester, at their digest time
	for _, uid := range st.Testers {
		set, err := s.store.GetSettings(ctx, uid)
		if err != nil {
			continue
		}
		loc := s.loc(ctx, uid)
		local := now.In(loc)
		hh, mm := clockOf(set.DigestTime)
		at := time.Date(local.Year(), local.Month(), local.Day(), hh, mm, 0, 0, loc)
		if local.Before(at) || local.Sub(at) > 2*time.Hour {
			continue
		}
		if !s.store.ReminderOnce(ctx, uid, fmt.Sprintf("to_test:%d:%s", t.ID, local.Format("2006-01-02"))) {
			continue
		}
		soon := 0
		for _, x := range waiting {
			if s.testInfo(st, x).due() {
				soon++
			}
		}
		title := fmt.Sprintf("%s: %d to test", t.Name, len(waiting))
		if len(waiting) == 1 {
			title = fmt.Sprintf("%s: 1 issue to test", t.Name)
		}
		if soon > 0 {
			title += fmt.Sprintf(", %d by tomorrow", soon)
		}
		var lines []string
		for i, x := range waiting {
			if i == 8 {
				lines = append(lines, fmt.Sprintf("…and %d more", len(waiting)-8))
				break
			}
			lines = append(lines, fmt.Sprintf("%s %s (%s)", x.Identifier, x.Title, s.testInfo(st, x).words()))
		}
		team := t.ID
		s.notifyPerson(ctx, store.Notification{UserID: uid, Kind: "to_test", TeamID: &team, ActorApp: "system",
			Title: title, Body: strings.Join(lines, "\n")}, page)
		if st.TestEmail && s.mailer.Ready() {
			if u, err := s.store.GetUser(ctx, uid); err == nil && u != nil && u.Email != "" {
				subject, body := s.testDigestMail(st, t, waiting, base, page, local)
				to := u.Email
				go func() {
					c, cancel := context.WithTimeout(context.Background(), 45*time.Second)
					defer cancel()
					if err := s.mailer.Send(c, to, subject, body); err != nil {
						s.log.Warn("testing e-mail", "user", uid, "err", err)
					}
				}()
			}
		}
	}
}

// testDigestMail: the testers' daily e-mail, what must be tested by tomorrow
// first, then the rest, each with its link.
func (s *Server) testDigestMail(st releaseSettings, t *store.Team, waiting []*shipRow, base, page string, now time.Time) (string, string) {
	var soon, rest []string
	for _, x := range waiting {
		ti := s.testInfo(st, x)
		line := fmt.Sprintf("- %s %s\n  %s · %s/issue/%s", x.Identifier, x.Title, ti.words(), base, x.Identifier)
		if x.EpicIdent != "" {
			line += "\n  Epic: " + x.EpicIdent + " " + x.EpicTitle
		}
		if ti.due() {
			soon = append(soon, line)
		} else {
			rest = append(rest, line)
		}
	}
	subject := fmt.Sprintf("%s: %d to test", t.Name, len(waiting))
	if len(soon) > 0 {
		subject = fmt.Sprintf("%s: test %d by tomorrow (%d waiting)", t.Name, len(soon), len(waiting))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "What waits for your user test in %s, %s.\n\n", t.Name, now.Format("Monday 2 January"))
	if len(soon) > 0 {
		b.WriteString("Test these by tomorrow:\n" + strings.Join(soon, "\n") + "\n\n")
	}
	if len(rest) > 0 {
		b.WriteString("Also waiting:\n" + strings.Join(rest, "\n") + "\n\n")
	}
	b.WriteString("Mark each one as tested on the Releases page: " + page + "\n")
	return subject, b.String()
}

// testingEpic: an epic whose issues are in user testing.
type testingEpic struct {
	ID         int64  `json:"id"`
	Identifier string `json:"identifier"`
	Title      string `json:"title"`
	Waiting    int    `json:"waiting"` // its issues waiting for a user test
	Next       int    `json:"next"`    // of those, in the next push
}

// epicsInUserTest: the epics in user testing (one of their issues waits for a
// user test), the most waiting first.
func epicsInUserTest(toTest []*shipRow) []testingEpic {
	m := map[int64]*testingEpic{}
	var order []int64
	for _, x := range toTest {
		if x.EpicID == nil {
			continue
		}
		e := m[*x.EpicID]
		if e == nil {
			e = &testingEpic{ID: *x.EpicID, Identifier: x.EpicIdent, Title: x.EpicTitle}
			m[*x.EpicID] = e
			order = append(order, *x.EpicID)
		}
		e.Waiting++
		if x.Next {
			e.Next++
		}
	}
	out := []testingEpic{}
	for _, id := range order {
		out = append(out, *m[id])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Waiting > out[j].Waiting })
	return out
}

// teamEpicList: the team's epics, for the Releases filters and the hand-over
// dialog: how many of their issues are done and not user tested yet (those go
// to the testers at a hand-over), how many are still open, and whether the
// epic is handed over already.
func (s *Server) teamEpicList(ctx context.Context, teamID int64) []map[string]any {
	out := []map[string]any{}
	rows, err := s.store.DB.QueryContext(ctx, `SELECT i.id, t.key || '-' || i.number, i.title,
		(SELECT COUNT(1) FROM issues c JOIN workflow_states cs ON cs.id = c.state_id LEFT JOIN issue_ship csh ON csh.issue_id = c.id
			WHERE c.epic_id = i.id AND c.deleted_at IS NULL AND c.is_epic = 0 AND cs.type = 'completed'
			AND csh.user_tested_at IS NULL AND csh.told_at IS NULL AND COALESCE(csh.no_release, 0) = 0),
		(SELECT COUNT(1) FROM issues c JOIN workflow_states cs ON cs.id = c.state_id
			WHERE c.epic_id = i.id AND c.deleted_at IS NULL AND c.is_epic = 0 AND cs.type NOT IN ('completed', 'canceled')),
		(SELECT sh.handed_over_at FROM issue_ship sh WHERE sh.issue_id = i.id),
		EXISTS (SELECT 1 FROM epic_plans np WHERE np.issue_id = i.id AND np.no_user_testing = 1)
		FROM issues i JOIN teams t ON t.id = i.team_id
		WHERE i.team_id = ? AND i.is_epic = 1 AND i.deleted_at IS NULL ORDER BY i.number DESC`, teamID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var ident, title string
		var done, open int
		var handed sql.NullString
		var noUser bool
		if rows.Scan(&id, &ident, &title, &done, &open, &handed, &noUser) == nil {
			m := map[string]any{"id": id, "identifier": ident, "title": title, "done": done, "open": open}
			if noUser {
				m["no_user_test"] = true // goes without user testing: nothing to hand over
			}
			if handed.Valid {
				m["handed_over_at"] = handed.String
			}
			out = append(out, m)
		}
	}
	return out
}

// epicIssueIDs: the issues in an epic.
func (s *Server) epicIssueIDs(ctx context.Context, epicID int64) []int64 {
	var out []int64
	rows, err := s.store.DB.QueryContext(ctx, `SELECT id FROM issues WHERE epic_id = ? AND deleted_at IS NULL`, epicID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out
}

// ---------- for Pocket AI ----------

type aiShip struct {
	Identifier   string    `json:"identifier"`
	Title        string    `json:"title"`
	URL          string    `json:"url"`
	State        string    `json:"state"`
	Project      string    `json:"project,omitempty"`
	Epic         string    `json:"epic,omitempty"`
	Owner        string    `json:"owner,omitempty"`
	RequestedBy  string    `json:"requested_by,omitempty"`
	EngTested    string    `json:"engineer_tested,omitempty"` // "Name, date"
	UserTested   string    `json:"user_tested,omitempty"`
	HandedOver   string    `json:"handed_over_to_user_testing,omitempty"` // "Name, date" (or "with its epic")
	Live         string    `json:"live_in,omitempty"`                     // version, date
	NextPush     bool      `json:"in_next_push,omitempty"`                // merged on development, not on production yet
	Flag         string    `json:"flag,omitempty"`
	FlagProd     string    `json:"flag_in_production,omitempty"` // on | off | partial | unset
	FlagDev      string    `json:"flag_in_development,omitempty"`
	UsersTold    string    `json:"users_told,omitempty"`
	NoRelease    bool      `json:"no_release_needed,omitempty"`
	ToTest       *testInfo `json:"user_test,omitempty"`
	MoreLiveFrom string    `json:"rest_live_in,omitempty"`
}

func (s *Server) handleReleasesAI(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	a := s.accessOf(r)
	t, err := s.loadTeam(r, a, chi.URLParam(r, "ref"), needRead)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	st := s.releaseSettingsOf(ctx, t.ID)
	if !st.Enabled {
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false, "note": "Release tracking is off for " + t.Name + " (Team settings → Releases)."})
		return
	}
	rows, err := s.shipRows(ctx, t.ID, 0)
	if err != nil {
		s.fail(w, err, "releases")
		return
	}
	var pendingOut map[string]any
	if p := s.pendingOf(ctx, t, false); p != nil {
		_, ids := s.pendingMatched(ctx, t, p)
		s.markNext(ctx, t.ID, rows, ids)
		pendingOut = map[string]any{"branch": p.Branch, "since_release": p.Base, "error": p.Error}
		if pages := s.pagesOf(ctx, t, p, 10*time.Minute); pages != nil { // pages it adds, renames, moves or removes, and which wait for an OK
			pendingOut["page_changes"] = aiPages(pages)
		}
	}
	base := strings.TrimRight(s.cfg.BaseURL, "/")
	name := func(id *int64) string {
		if id == nil {
			return ""
		}
		if u, err := s.store.GetUser(ctx, *id); err == nil && u != nil {
			return firstNonEmpty(u.Name, u.Email)
		}
		return ""
	}
	day := func(p *string) string {
		if p == nil || len(*p) < 10 {
			return ""
		}
		return (*p)[:10]
	}
	who := func(by *int64, at *string, from string) string {
		if at == nil {
			return ""
		}
		if from != "" {
			return "all sub-issues, " + day(at)
		}
		return strings.TrimPrefix(name(by)+", "+day(at), ", ")
	}
	conv := func(x *shipRow) aiShip {
		o := aiShip{Identifier: x.Identifier, Title: x.Title, URL: base + "/issue/" + x.Identifier, State: x.StateName, Project: x.ProjectName,
			Owner: name(x.AssigneeID), RequestedBy: requestedWords(x), NextPush: x.Next, NoRelease: x.NoRelease, MoreLiveFrom: x.MoreSince,
			EngTested: who(x.TestedBy, x.TestedAt, x.TestedFrom), UserTested: who(x.UserTestedBy, x.UserTestedAt, x.UserTestedFrom), ToTest: s.testInfo(st, x)}
		if x.TestedCI != "" && x.TestedAt != nil {
			o.EngTested = "its pull requests' checks passed, " + day(x.TestedAt)
		}
		if x.HandedOverAt != nil {
			o.HandedOver = who(x.HandedOverBy, x.HandedOverAt, "")
			if x.HandedFrom == "epic" {
				o.HandedOver = "with its epic, " + day(x.HandedOverAt)
			}
		}
		if x.EpicIdent != "" {
			o.Epic = x.EpicIdent + " " + x.EpicTitle
		}
		if x.ReleaseID != nil {
			o.Live = strings.TrimSuffix(x.Version+", "+day(x.ReleasedAt), ", ")
		}
		if x.Flag != "" {
			o.Flag = x.Flag
			if x.FlagState != nil {
				o.FlagProd, o.FlagDev = x.FlagState.Prod, x.FlagState.Dev
			}
		}
		if x.ToldAt != nil {
			o.UsersTold = day(x.ToldAt)
		}
		return o
	}
	ready, next, toTest, behind, waiting := []aiShip{}, []aiShip{}, []aiShip{}, []aiShip{}, []aiShip{}
	var testRows []*shipRow
	for _, x := range rows {
		if x.ParentID != nil || x.isEpic {
			continue
		}
		if s.testInfo(st, x) != nil {
			testRows = append(testRows, x)
		}
		switch {
		case x.Next:
			next = append(next, conv(x))
		case x.ToldAt != nil:
		case x.testsDone(st) && x.released() && x.flagOff():
			behind = append(behind, conv(x))
		case x.testsDone(st) && x.released():
			ready = append(ready, conv(x))
		case x.released():
			waiting = append(waiting, conv(x))
		case x.NoRelease:
		case x.StateType == "completed" && x.CompletedAt != nil && *x.CompletedAt >= st.Since:
			waiting = append(waiting, conv(x))
		}
	}
	sort.Slice(testRows, func(i, j int) bool { return s.testInfo(st, testRows[i]).Since < s.testInfo(st, testRows[j]).Since })
	for _, x := range testRows {
		toTest = append(toTest, conv(x))
	}
	for _, l := range [][]aiShip{ready, next, behind, waiting} {
		sort.Slice(l, func(i, j int) bool { return l[i].Identifier > l[j].Identifier })
	}
	cut := func(l []aiShip) []aiShip {
		if len(l) > 60 {
			return l[:60]
		}
		return l
	}
	out := map[string]any{
		"team": t.Key, "releases_page": base + "/team/" + t.Key + "/releases", "today": testNow().Format("2006-01-02"),
		"user_testing": st.userTesting(), "testing_days": st.TestDays,
		"counts":            map[string]int{"ready_to_announce": len(ready), "next_push": len(next), "to_test": len(toTest), "behind_flag_off": len(behind), "done_not_ready": len(waiting)},
		"ready_to_announce": cut(ready), "next_push": cut(next), "to_test": cut(toTest), "behind_flag_off": cut(behind), "done_not_ready": cut(waiting),
		"next_release": pendingOut,
	}
	if ep := epicsInUserTest(testRows); len(ep) > 0 {
		out["epics_in_user_testing"] = ep // "User testing running – check before pushing"
	}
	if st.userTesting() {
		var testers []string
		for _, id := range st.Testers {
			testers = append(testers, name(&id))
		}
		out["user_testers"] = testers
	}
	if rels, err := s.teamReleases(ctx, t.ID, 1); err == nil && len(rels) > 0 {
		out["last_release"] = map[string]string{"version": rels[0].Version, "published": rels[0].PublishedAt}
	}
	part := r.URL.Query().Get("part")
	if len(st.FlagEnvs) > 0 {
		type aiFlag struct {
			Name        string            `json:"name"`
			Dev         string            `json:"development"`
			Prod        string            `json:"production"`
			Envs        map[string]string `json:"environments"`
			BehindSince string            `json:"on_in_development_since,omitempty"`
			DaysBehind  int               `json:"days_on_in_development_not_production,omitempty"`
			Issues      []string          `json:"issues,omitempty"`
		}
		flags := []aiFlag{}
		for _, fs := range s.flagStates(ctx, t.ID, st.FlagEnvs) {
			if fs.Dev == "unset" && fs.Prod == "unset" {
				continue
			}
			af := aiFlag{Name: fs.Name, Dev: fs.Dev, Prod: fs.Prod, Envs: fs.Envs, BehindSince: day(&fs.BehindSince)}
			if at, err := time.Parse(time.RFC3339Nano, fs.BehindSince); err == nil {
				af.DaysBehind = int(testNow().Sub(at).Hours() / 24)
			}
			for _, x := range rows {
				if x.Flag == fs.Name && x.ParentID == nil && !x.isEpic {
					af.Issues = append(af.Issues, x.Identifier)
				}
			}
			sort.Strings(af.Issues)
			// the whole list only when asked for; otherwise the ones that matter
			if part == "flags" || (fs.Dev == "on" && fs.Prod != "on") || len(af.Issues) > 0 {
				flags = append(flags, af)
			}
		}
		sort.Slice(flags, func(i, j int) bool { return flags[i].Name < flags[j].Name })
		out["flags"] = flags
		out["flags_note"] = "Flags read from the env files per environment: " + strings.Join(envNames(st.FlagEnvs), ", ") + ". Without part=flags only flags on in development but not in production, or with issues, are listed."
	}
	switch part {
	case "ready":
		out = pick(out, "ready_to_announce", "behind_flag_off")
	case "next":
		out = pick(out, "next_push", "next_release")
	case "to_test":
		out = pick(out, "to_test", "user_testers", "testing_days", "today", "epics_in_user_testing")
	case "flags":
		out = pick(out, "flags", "flags_note", "behind_flag_off")
	}
	writeJSON(w, http.StatusOK, out)
}

// pick keeps the given keys and the team's basics.
func pick(m map[string]any, keys ...string) map[string]any {
	out := map[string]any{}
	for _, k := range append(keys, "team", "releases_page", "counts", "user_testing") {
		if v, ok := m[k]; ok {
			out[k] = v
		}
	}
	return out
}

func requestedWords(x *shipRow) string {
	switch x.Requested {
	case "client":
		return strings.TrimSpace(firstNonEmpty(x.ClientName, "Client") + " " + x.RequestedUser)
	case "internal":
		return strings.TrimSpace("Internal " + x.RequestedUser)
	}
	return ""
}
