package server

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"

	core "github.com/abjelosevic88/pocket-homelab-core/sdk"
	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// Pocket Core app links (docs/links.md in pocket-homelab-core): another
// Pocket app may act here for a person with a pcx_ token, only within these
// scopes. Every route not listed in linkRoutes stays closed to it.

var linkOffers = []core.Offer{
	{Scope: "projects:read", Name: "See your projects and issues", Description: "Read your teams, issues, projects, milestones and cycles, with their comments, shared notes, docs and attached files, the dates for a calendar, and what links to a contact, a note or a drawing (Pocket Calendar's \"Project deadlines\", Pocket Contacts' projects of a person, Pocket Day's work on a day, Pocket Draw's \"Used in\")."},
	{Scope: "projects:write", Name: "Create issues and projects", Description: "Create issues, projects (Pocket Forms' \"Start a project\" from a client's brief) and comments, post project updates, link pull requests to issues and add facts to a team's AI memory; change only the issues that app created itself."},
	{Scope: "worklog:read", Name: "See time logged on issues", Description: "Read the time you logged on issues (issue, date, length; never your notes) and pick an issue to track time for (Pocket Time)."},
	{Scope: "worklog:write", Name: "Log time on issues", Description: "Log time you tracked elsewhere on an issue (Pocket Time writes a finished timer back); change or remove only the time that app logged itself."},
	records.Offer(),
}

// portable is what Pocket Move may copy out and bring in for a person
// (docs/move.md in pocket-homelab-core; move.go): the issues they wrote or
// are assigned to, in the teams they belong to, with their own comments.
// Register adds move:export/import.
var portable = &core.Portable{
	Exports: []core.PortableExport{
		{Path: "/api/v1/export.json", File: "projects.json", Kind: core.KindPocket, Title: "The issues you wrote or are assigned to, with their team, status, labels, project and your own comments"},
		{Path: "/api/v1/export/my-issues.csv", File: "issues.csv", Kind: core.KindCSV, Title: "The same issues as a table (Linear's columns)"},
	},
	Imports: []core.PortableImport{
		{Path: "/api/v1/import", Kind: core.KindPocket, ContentType: "application/json", MaxBytes: 64 << 20, Title: "Adds the issues to the team with the same key, else to your first team, as yours, with your comments; issues you already have there (same title and date) are skipped"},
	},
}

// capabilities is what Pocket Search, Pocket Day and Pocket Hub may ask
// (docs/capabilities.md in pocket-homelab-core; capabilities.go), each on its
// one route under /api/v1/pocket. Register adds pocket:search/day/widget/capture.
// All four answer for this instance only, never for a connected one.
var capabilities = core.Capabilities{
	Search: &core.Searchable{What: "The issues of your teams, by identifier (WEB-12), title and description", Kinds: []string{"issue"}, Bangs: []string{"issues", "issue", "projects"}},
	Day:    &core.DayFeed{Label: "Projects", One: "issue", Many: "issues", Unit: "count", What: "The issues you created, completed, changed or commented on that day, the time you tracked on them and the project updates you posted"},
	Widget: &core.Widget{Title: "My issues", What: "The open issues assigned to you: what is in progress first, then by priority and due date"},
	Capture: &core.QuickCapture{Kinds: []core.CaptureKind{{Kind: "issue", Label: "Issue",
		What: "A new issue in your default team; start the line with a team's key (\"WEB: Fix login\") to put it in another", Fields: []string{"title"}}}},
}

type linkRoute struct {
	methods string
	path    *regexp.Regexp
	scope   string
}

var linkRoutes = []linkRoute{
	{"GET", regexp.MustCompile(`^/api/v1/auth/me$`), ""},
	{"GET", regexp.MustCompile(`^/api/v1/(teams|issues|projects|cycles|calendar|related|mentions|search|dashboard|people|bootstrap|workspaces|roadmap)$`), "projects:read"},
	{"GET", regexp.MustCompile(`^/api/v1/day/[0-9]{4}-[0-9]{2}-[0-9]{2}$`), "projects:read"},
	{"GET", regexp.MustCompile(`^/api/v1/(teams|issues|projects|cycles|milestones)/[A-Za-z0-9-]+(/(states|labels|members|cycles|comments|history|relations|attachments|milestones|updates|docs|links|contacts|sub-issues))?$`), "projects:read"},
	// what an issue or project holds, for Pocket AI notebooks: shared notes, the
	// person's notes about it, attached files and project docs
	{"GET", regexp.MustCompile(`^/api/v1/issues/[A-Za-z0-9-]+/(shared-notes|notes)(/[A-Za-z0-9-]+(/content)?)?$`), "projects:read"},
	{"GET", regexp.MustCompile(`^/api/v1/attachments/[0-9]+/file$`), "projects:read"},
	{"GET", regexp.MustCompile(`^/api/v1/docs/[0-9]+$`), "projects:read"},
	{"POST", regexp.MustCompile(`^/api/v1/issues$`), "projects:write"},
	{"POST", regexp.MustCompile(`^/api/v1/projects$`), "projects:write"},
	{"PATCH", regexp.MustCompile(`^/api/v1/issues/[A-Za-z0-9-]+$`), "projects:write"},
	{"POST", regexp.MustCompile(`^/api/v1/issues/[A-Za-z0-9-]+/comments$`), "projects:write"},
	{"POST", regexp.MustCompile(`^/api/v1/projects/[0-9]+/updates$`), "projects:write"},
	{"POST", regexp.MustCompile(`^/api/v1/teams/[A-Za-z0-9-]+/memory$`), "projects:write"},
	{"POST", regexp.MustCompile(`^/api/v1/issues/[A-Za-z0-9-]+/pull-requests$`), "projects:write"},
	{"POST", regexp.MustCompile(`^/api/v1/issues/[A-Za-z0-9-]+/relations$`), "projects:write"},
	// the worklog contract (worklog.go; docs/worklog.md in pocket-homelab-time)
	{"GET", regexp.MustCompile(`^/api/v1/worklog(/items)?$`), "worklog:read"},
	{"POST", regexp.MustCompile(`^/api/v1/worklog$`), "worklog:write"},
	{"DELETE", regexp.MustCompile(`^/api/v1/worklog/[^/]+$`), "worklog:write"},
}

var errLinkScope = errors.New("outside the link's scope")

func linkAllows(scopes []string, r *http.Request) bool {
	if portable.LinkAllows(scopes, r) || capabilities.LinkAllows(scopes, r) || records.LinkAllows(scopes, r) {
		return true
	}
	path := r.URL.Path
	if p, ok := r.Context().Value(agentPathKey).(string); ok && p != "" {
		path = p // the workspace guard's own /r/{id} detour, checked as asked
	}
	for _, lr := range linkRoutes {
		if !strings.Contains(" "+lr.methods+" ", " "+r.Method+" ") || !lr.path.MatchString(path) {
			continue
		}
		if lr.scope == "" {
			return true
		}
		for _, sc := range scopes {
			if sc == lr.scope {
				return true
			}
		}
	}
	return false
}

// linkUser validates a pcx_ token and maps it to the person it acts for.
func (s *Server) linkUser(ctx context.Context, tok string, r *http.Request) (*store.User, error) {
	in, err := s.core.Introspect(ctx, tok)
	if err != nil {
		return nil, err
	}
	if !in.Active || !in.Delegated() || in.User == nil || in.User.Email == "" {
		return nil, http.ErrNoCookie
	}
	if !linkAllows(strings.Fields(in.Scope), r) {
		return nil, errLinkScope
	}
	app := "link"
	if in.App != nil && in.App.Slug != "" {
		app = in.App.Slug
	}
	s.linkApps.Store(tok, app) // the slug: Core's introspection names the app as an object
	return s.coreIdentityUser(ctx, in)
}

// linkApp is the Pocket app acting through a link token ("" otherwise).
func (s *Server) linkApp(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(strings.ToLower(h), "bearer ") {
		return ""
	}
	tok := strings.TrimSpace(h[7:])
	if !core.IsLinkToken(tok) {
		return ""
	}
	if v, ok := s.linkApps.Load(tok); ok {
		if app, ok := v.(string); ok {
			return app
		}
	}
	return "link"
}

// source names who wrote a change: the acting app, "" for the web app and the API.
func (s *Server) source(r *http.Request) string {
	return s.linkApp(r)
}

// reportModes tells Core how each person reaches the Pocket apps used here
// (Core, Direct or off).
func (s *Server) reportModes(ctx context.Context) {
	if !s.core.Configured() {
		return
	}
	var modes []core.ConnMode
	for _, uid := range s.store.UserIDs(ctx) {
		email := s.userEmail(ctx, uid)
		if email == "" {
			continue
		}
		st, err := s.store.GetSettings(ctx, uid)
		if err != nil {
			continue
		}
		for _, app := range pocketApps {
			modes = append(modes, core.ConnMode{User: email, Target: app.Slug, Mode: s.appMode(st, app)})
		}
	}
	if err := s.core.ReportModes(ctx, modes); err != nil {
		s.log.Debug("pocket core: report modes", "err", err)
	}
}

func (s *Server) userEmail(ctx context.Context, uid int64) string {
	if u, err := s.store.GetUser(ctx, uid); err == nil {
		return u.Email
	}
	return ""
}
