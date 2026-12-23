package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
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

// Feature flags: a feature is often merged and released but switched off in
// production, so users can't see it yet. The team says where its flags live
// (Team settings → Releases → Feature flags: per environment, a branch or tag
// and the env files read in order, later ones overriding earlier ones), and
// every flag (a NAME="true"/"false" line) is read with its value per
// environment and when that value last changed (the commit that set it).
//
// An issue's flag is found from its merged pull requests (the flag names their
// changed lines add or use, preferring a flag the pull request adds to an env
// file), or set by hand on the issue; an issue without one takes its parent
// issue's or its epic's. Tested and live issues whose flag is off in
// production are not ready to announce: they are listed as "Behind a flag".

func init() {
	extraRoutes = append(extraRoutes, func(s *Server, r chi.Router) {
		r.Post("/teams/{ref}/releases/flags/read", s.handleReadFlags)
		r.Get("/teams/{ref}/releases/flags/suggest", s.handleSuggestFlagEnvs)
	})
}

// flagEnv is one environment flags are read for.
type flagEnv struct {
	Name  string   `json:"name"`  // e.g. Development, VS production
	Ref   string   `json:"ref"`   // branch or tag ('' = the development branch, or the last release for production)
	Files []string `json:"files"` // env files read in order (later ones override)
	Prod  bool     `json:"prod"`  // a production environment (users see it)
}

var (
	flagNameRe   = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,99}$`)
	flagFileRe   = regexp.MustCompile(`^[A-Za-z0-9._/-]{1,200}$`)
	flagLineRe   = regexp.MustCompile(`^\s*(?:export\s+)?([A-Z][A-Z0-9_]*)\s*=\s*["']?(?i:(true|false))["']?\s*(?:#.*)?$`)
	envSetLineRe = regexp.MustCompile(`^\s*(?:export\s+)?([A-Z][A-Z0-9_]*)\s*=`)
	upperTokenRe = regexp.MustCompile(`\b[A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+\b`)
	envFileRe    = regexp.MustCompile(`(^|/)\.env[^/]*$`)
	// "Feature flag: NAME" / "Feature flag: none" in a pull request's description
	declaredFlagRe = regexp.MustCompile(`(?im)^[ \t>*_#-]*feature[ _-]?flags?[ \t*_]*[:=][ \t]*(.*)$`)
)

// parseDeclaredFlag reads the flag a pull request's description names: the
// flag, "-" for none, "" when it says nothing (or only the template's placeholder).
func parseDeclaredFlag(body string) string {
	for _, m := range declaredFlagRe.FindAllStringSubmatch(body, -1) {
		v := strings.TrimSpace(strings.NewReplacer("`", " ", "*", " ", "<", " ", ">", " ", "[", " ", "]", " ").Replace(m[1]))
		for _, t := range upperTokenRe.FindAllString(v, -1) {
			switch t {
			case "FLAG_NAME", "FEATURE_FLAG", "YOUR_FLAG", "FLAG_NAME_ENABLED", "MY_FLAG":
				continue
			}
			if flagNameRe.MatchString(t) {
				return t
			}
		}
		low := strings.ToLower(strings.Trim(v, " .-_"))
		if low == "" && strings.Contains(v, "-") {
			return "-"
		}
		for _, w := range []string{"none", "no flag", "no", "n/a", "na", "nema", "not needed", "not behind a flag"} {
			if low == w || (strings.HasPrefix(low, w+" ") && w != "no") || strings.HasPrefix(low, w+",") || strings.HasPrefix(low, w+".") {
				return "-"
			}
		}
	}
	return ""
}

func cleanFlagEnvs(in []flagEnv) ([]flagEnv, error) {
	if len(in) > 8 {
		return nil, badRequest("up to 8 environments")
	}
	out := []flagEnv{}
	seen := map[string]bool{}
	for _, e := range in {
		e.Name = strings.Join(strings.Fields(e.Name), " ")
		if e.Name == "" || len(e.Name) > 40 {
			return nil, badRequest("name each environment (up to 40 characters)")
		}
		if seen[strings.ToLower(e.Name)] {
			return nil, badRequest("two environments are called " + e.Name)
		}
		seen[strings.ToLower(e.Name)] = true
		e.Ref = strings.TrimSpace(e.Ref)
		if e.Ref != "" && !branchNameRe.MatchString(e.Ref) {
			return nil, badRequest(e.Name + ": that is not a branch or tag name")
		}
		files := []string{}
		for _, f := range e.Files {
			f = strings.Trim(strings.TrimSpace(f), "/")
			if f == "" {
				continue
			}
			if !flagFileRe.MatchString(f) || strings.Contains(f, "..") {
				return nil, badRequest(e.Name + ": " + f + " is not a file path in the repository")
			}
			files = append(files, f)
		}
		if len(files) == 0 || len(files) > 6 {
			return nil, badRequest(e.Name + ": name 1 to 6 env files, e.g. .env.shared.template, .env.production.template")
		}
		e.Files = files
		out = append(out, e)
	}
	return out, nil
}

// dropStaleFlagEnvs forgets the values of environments no longer configured.
func (s *Server) dropStaleFlagEnvs(ctx context.Context, teamID int64, envs []flagEnv) {
	names, _ := json.Marshal(envNames(envs))
	_, _ = s.store.DB.ExecContext(ctx, `DELETE FROM feature_flags WHERE team_id = ? AND env NOT IN (SELECT value FROM json_each(?))`, teamID, string(names))
	_, _ = s.store.DB.ExecContext(ctx, `DELETE FROM feature_flag_reads WHERE team_id = ? AND env NOT IN (SELECT value FROM json_each(?))`, teamID, string(names))
}

func envNames(envs []flagEnv) []string {
	out := make([]string, 0, len(envs))
	for _, e := range envs {
		out = append(out, e.Name)
	}
	return out
}

// ---------- reading the flags ----------

// flagReads keeps one read per team at a time.
var flagReads sync.Map // team id → struct{}

type flagValue struct {
	on   bool
	file string
	line int
}

// parseFlagFile finds NAME=true/false lines (commented ones don't count).
func parseFlagFile(text string) map[string]flagValue {
	out := map[string]flagValue{}
	for i, l := range strings.Split(text, "\n") {
		m := flagLineRe.FindStringSubmatch(strings.TrimRight(l, "\r"))
		if m == nil {
			continue
		}
		out[m[1]] = flagValue{on: strings.EqualFold(m[2], "true"), line: i + 1}
	}
	return out
}

// readFlags reads every environment's flags of the team from GitHub.
func (s *Server) readFlags(ctx context.Context, team *store.Team) error {
	if _, busy := flagReads.LoadOrStore(team.ID, struct{}{}); busy {
		return nil
	}
	defer flagReads.Delete(team.ID)
	st := s.releaseSettingsOf(ctx, team.ID)
	tok := s.store.TeamGitHubToken(ctx, team.ID)
	if !st.Enabled || st.Repo == "" || tok == "" || len(st.FlagEnvs) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var firstErr error
	for _, env := range st.FlagEnvs {
		ref, err := s.flagEnvRef(ctx, team.ID, st, tok, env)
		if err == nil {
			err = s.readFlagEnv(ctx, team.ID, st.Repo, tok, env, ref)
		}
		msg := ""
		if err != nil {
			msg = err.Error()
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", env.Name, err)
			}
		}
		_, _ = s.store.DB.ExecContext(ctx, `INSERT INTO feature_flag_reads (team_id, env, ref, read_at, error) VALUES (?,?,?,?,?)
			ON CONFLICT(team_id, env) DO UPDATE SET ref = excluded.ref, read_at = excluded.read_at, error = excluded.error`, team.ID, env.Name, ref, store.Now(), msg)
	}
	s.send(ctx, change{Kind: "team", TeamIDs: []int64{team.ID}, IDs: []int64{team.ID}})
	return firstErr
}

// flagEnvRef: the environment's branch or tag; production without one is the
// last release (what runs there), development the development branch.
func (s *Server) flagEnvRef(ctx context.Context, teamID int64, st releaseSettings, tok string, env flagEnv) (string, error) {
	if env.Ref != "" {
		return env.Ref, nil
	}
	if env.Prod {
		var v string
		_ = s.store.DB.QueryRowContext(ctx, `SELECT version FROM releases WHERE team_id = ? AND repo = ? ORDER BY published_at DESC, id DESC LIMIT 1`, teamID, st.Repo).Scan(&v)
		if v != "" {
			return v, nil
		}
		var latest ghRelease
		if err := githubGet(ctx, tok, "/repos/"+st.Repo+"/releases/latest", &latest); err != nil {
			return "", fmt.Errorf("no release yet to read production from: %w", err)
		}
		return latest.TagName, nil
	}
	if st.Branch != "" {
		return st.Branch, nil
	}
	var repo struct {
		DefaultBranch string `json:"default_branch"`
	}
	if err := githubGet(ctx, tok, "/repos/"+st.Repo, &repo); err != nil {
		return "", fmt.Errorf("reading the repository: %w", err)
	}
	return repo.DefaultBranch, nil
}

// githubFile reads one file of a repository at ref ("" + nil = no such file).
func githubFile(ctx context.Context, tok, repo, path, ref string) (string, error) {
	var f struct {
		Type     string `json:"type"`
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
	}
	p := "/repos/" + repo + "/contents/" + escapePath(path) + "?ref=" + url.QueryEscape(ref)
	if err := githubGet(ctx, tok, p, &f); err != nil {
		if strings.Contains(err.Error(), "404") {
			return "", nil
		}
		return "", fmt.Errorf("reading %s at %s: %w", path, ref, err)
	}
	if f.Type != "file" || f.Encoding != "base64" {
		return "", fmt.Errorf("%s at %s is not a file that can be read", path, ref)
	}
	b, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(f.Content, "\n", ""))
	if err != nil {
		return "", fmt.Errorf("reading %s: %w", path, err)
	}
	return string(b), nil
}

func escapePath(p string) string {
	parts := strings.Split(p, "/")
	for i := range parts {
		parts[i] = url.PathEscape(parts[i])
	}
	return strings.Join(parts, "/")
}

// githubBlame answers when each line of a file at ref last changed (line → time), through GitHub's GraphQL API.
func githubBlame(ctx context.Context, tok, repo, path, ref string) (map[int]string, error) {
	owner, name, _ := strings.Cut(repo, "/")
	q := map[string]any{
		"query":     `query($owner:String!,$name:String!,$ref:String!,$path:String!){repository(owner:$owner,name:$name){object(expression:$ref){... on Commit{blame(path:$path){ranges{startingLine endingLine commit{committedDate}}}}}}}`,
		"variables": map[string]string{"owner": owner, "name": name, "ref": ref, "path": path},
	}
	body, _ := json.Marshal(q)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, githubAPI+"/graphql", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "PocketProjects/"+Version)
	res, err := prHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub answered %d", res.StatusCode)
	}
	var out struct {
		Data struct {
			Repository struct {
				Object struct {
					Blame struct {
						Ranges []struct {
							StartingLine int `json:"startingLine"`
							EndingLine   int `json:"endingLine"`
							Commit       struct {
								CommittedDate string `json:"committedDate"`
							} `json:"commit"`
						} `json:"ranges"`
					} `json:"blame"`
				} `json:"object"`
			} `json:"repository"`
		} `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return nil, err
	}
	lines := map[int]string{}
	for _, r := range out.Data.Repository.Object.Blame.Ranges {
		at := r.Commit.CommittedDate
		if t, err := time.Parse(time.RFC3339, at); err == nil {
			at = t.UTC().Format(time.RFC3339Nano)
		}
		for l := r.StartingLine; l <= r.EndingLine && l-r.StartingLine < 100000; l++ {
			lines[l] = at
		}
	}
	return lines, nil
}

func (s *Server) readFlagEnv(ctx context.Context, teamID int64, repo, tok string, env flagEnv, ref string) error {
	values := map[string]flagValue{}
	found := 0
	for _, f := range env.Files {
		text, err := githubFile(ctx, tok, repo, f, ref)
		if err != nil {
			return err
		}
		if text == "" {
			continue
		}
		found++
		for name, v := range parseFlagFile(text) {
			v.file = f
			values[name] = v // a later file overrides an earlier one
		}
	}
	if found == 0 {
		return fmt.Errorf("none of its files is in %s at %s", repo, ref)
	}
	// when each value was set: the commit of its line (best effort)
	blames := map[string]map[int]string{}
	for _, v := range values {
		if _, ok := blames[v.file]; ok {
			continue
		}
		b, err := githubBlame(ctx, tok, repo, v.file, ref)
		if err != nil {
			s.log.Debug("flag blame", "file", v.file, "err", err)
		}
		blames[v.file] = b
	}
	type old struct {
		value   sql.NullInt64
		changed sql.NullString
	}
	before := map[string]old{}
	rows, err := s.store.DB.QueryContext(ctx, `SELECT name, value, changed_at FROM feature_flags WHERE team_id = ? AND env = ?`, teamID, env.Name)
	if err != nil {
		return err
	}
	for rows.Next() {
		var n string
		var o old
		if rows.Scan(&n, &o.value, &o.changed) == nil {
			before[n] = o
		}
	}
	rows.Close()
	now := store.Now()
	for name, v := range values {
		val := int64(0)
		if v.on {
			val = 1
		}
		set := blames[v.file][v.line]
		o, had := before[name]
		changed := set
		if had && o.value.Valid && o.value.Int64 == val {
			changed = firstNonEmpty(o.changed.String, set) // unchanged since the last read
		} else if had && (!o.changed.Valid || set == "" || set < o.changed.String) {
			changed = now // it changed since the last read (a release, a reverted line…)
		}
		var ch any
		if changed != "" {
			ch = changed
		}
		_, _ = s.store.DB.ExecContext(ctx, `INSERT INTO feature_flags (team_id, env, name, value, file, changed_at, seen_at) VALUES (?,?,?,?,?,?,?)
			ON CONFLICT(team_id, env, name) DO UPDATE SET value = excluded.value, file = excluded.file, changed_at = excluded.changed_at, seen_at = excluded.seen_at`,
			teamID, env.Name, name, val, v.file, ch, now)
	}
	for name, o := range before {
		if _, ok := values[name]; ok {
			continue
		}
		if o.value.Valid { // no longer set there
			_, _ = s.store.DB.ExecContext(ctx, `UPDATE feature_flags SET value = NULL, file = '', changed_at = ?, seen_at = ? WHERE team_id = ? AND env = ? AND name = ?`, now, now, teamID, env.Name, name)
		}
	}
	return nil
}

// flagsDue reads the flags of a team when the last read is older than 30 minutes.
func (s *Server) flagsDue(ctx context.Context, team *store.Team) {
	st := s.releaseSettingsOf(ctx, team.ID)
	if len(st.FlagEnvs) == 0 {
		return
	}
	var last string
	_ = s.store.DB.QueryRowContext(ctx, `SELECT MIN(read_at) FROM feature_flag_reads WHERE team_id = ?`, team.ID).Scan(&last)
	var n int
	_ = s.store.DB.QueryRowContext(ctx, `SELECT COUNT(1) FROM feature_flag_reads WHERE team_id = ?`, team.ID).Scan(&n)
	if at, err := time.Parse(time.RFC3339Nano, last); err == nil && n >= len(st.FlagEnvs) && time.Since(at) < 30*time.Minute {
		return
	}
	if err := s.readFlags(ctx, team); err != nil {
		s.log.Warn("feature flags", "team", team.Key, "err", err)
	}
}

func (s *Server) handleReadFlags(w http.ResponseWriter, r *http.Request) {
	t, err := s.loadTeam(r, s.accessOf(r), chi.URLParam(r, "ref"), needWrite)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	if err := s.readFlags(r.Context(), t); err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	s.readPRFlags(r.Context(), t, 60)
	writeJSON(w, http.StatusOK, map[string]any{"flags": len(s.flagNames(r.Context(), t.ID))})
}

// handleSuggestFlagEnvs guesses the environments from the env files at the
// repository's root: shared/common files are read first, then one file per
// environment (names with "prod" are production, with "dev" development).
func (s *Server) handleSuggestFlagEnvs(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, err := s.loadTeam(r, s.accessOf(r), chi.URLParam(r, "ref"), needAdmin)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	st := s.releaseSettingsOf(ctx, t.ID)
	tok := s.store.TeamGitHubToken(ctx, t.ID)
	if st.Repo == "" || tok == "" {
		writeErr(w, http.StatusBadRequest, "choose the production repository and add a GitHub token first")
		return
	}
	var list []struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	ref := firstNonEmpty(st.Branch, "HEAD")
	if err := githubGet(ctx, tok, "/repos/"+st.Repo+"/contents/?ref="+url.QueryEscape(ref), &list); err != nil {
		writeErr(w, http.StatusBadGateway, "reading the repository: "+err.Error())
		return
	}
	var files []string
	for _, f := range list {
		if f.Type == "file" && strings.HasPrefix(f.Name, ".env") {
			files = append(files, f.Name)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"files": files, "envs": suggestFlagEnvs(files)})
}

func suggestFlagEnvs(files []string) []flagEnv {
	var base, dev, prod []string
	for _, f := range files {
		l := strings.ToLower(f)
		switch {
		case strings.Contains(l, "local") || strings.Contains(l, "test") || strings.Contains(l, "ci") || strings.Contains(l, "override") || strings.Contains(l, "demo"):
		case strings.Contains(l, "shared") || strings.Contains(l, "common") || l == ".env.template" || l == ".env.example" || l == ".env.defaults":
			base = append(base, f)
		case strings.Contains(l, "prod"):
			prod = append(prod, f)
		case strings.Contains(l, "dev"):
			dev = append(dev, f)
		}
	}
	envs := []flagEnv{}
	name := func(f string) string {
		n := strings.TrimPrefix(f, ".env.")
		n = strings.TrimSuffix(strings.TrimSuffix(n, ".template"), ".example")
		n = strings.ReplaceAll(n, "-", " ")
		if n == "" {
			return f
		}
		return strings.ToUpper(n[:1]) + n[1:]
	}
	for _, f := range dev {
		envs = append(envs, flagEnv{Name: name(f), Files: append(append([]string{}, base...), f)})
	}
	for _, f := range prod {
		envs = append(envs, flagEnv{Name: name(f), Files: append(append([]string{}, base...), f), Prod: true})
	}
	return envs
}

// ---------- the flags of the team, and of each issue ----------

// flagState is a flag's value in each environment and what it adds up to.
type flagState struct {
	Name string            `json:"name"`
	Envs map[string]string `json:"envs"` // env → on | off | unset
	Dev  string            `json:"dev"`  // on | off | partial | unset (development environments)
	Prod string            `json:"prod"` // on | off | partial | unset (production environments)
	// when each value was set there (env → time)
	Changed map[string]string `json:"changed"`
	// on in development but not (everywhere) in production: since when it is on in development
	BehindSince string `json:"behind_since,omitempty"`
}

func (s *Server) flagNames(ctx context.Context, teamID int64) []string {
	out := []string{}
	rows, err := s.store.DB.QueryContext(ctx, `SELECT DISTINCT name FROM feature_flags WHERE team_id = ? AND value IS NOT NULL ORDER BY name`, teamID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if rows.Scan(&n) == nil {
			out = append(out, n)
		}
	}
	return out
}

// flagStates reads every flag's values per environment.
func (s *Server) flagStates(ctx context.Context, teamID int64, envs []flagEnv) map[string]*flagState {
	out := map[string]*flagState{}
	if len(envs) == 0 {
		return out
	}
	prod := map[string]bool{}
	for _, e := range envs {
		prod[e.Name] = e.Prod
	}
	rows, err := s.store.DB.QueryContext(ctx, `SELECT env, name, value, COALESCE(changed_at, '') FROM feature_flags WHERE team_id = ?`, teamID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var env, name, changed string
		var v sql.NullInt64
		if rows.Scan(&env, &name, &v, &changed) != nil {
			continue
		}
		if _, ok := prod[env]; !ok {
			continue
		}
		f := out[name]
		if f == nil {
			f = &flagState{Name: name, Envs: map[string]string{}, Changed: map[string]string{}}
			out[name] = f
		}
		val := "unset"
		if v.Valid {
			val = map[bool]string{true: "on", false: "off"}[v.Int64 == 1]
		}
		f.Envs[env] = val
		if changed != "" {
			f.Changed[env] = changed
		}
	}
	for _, f := range out {
		sum := func(wantProd bool) string {
			on, off, n := 0, 0, 0
			for _, e := range envs {
				if e.Prod != wantProd {
					continue
				}
				n++
				switch f.Envs[e.Name] {
				case "on":
					on++
				default:
					off++ // not set = the code's default, off for a flag
				}
			}
			switch {
			case n == 0:
				return "unset"
			case on == n:
				return "on"
			case on == 0:
				if f.allUnset(envs, wantProd) {
					return "unset"
				}
				return "off"
			}
			_ = off
			return "partial"
		}
		f.Dev, f.Prod = sum(false), sum(true)
		if f.Dev == "on" && f.Prod != "on" {
			for _, e := range envs {
				if !e.Prod && f.Changed[e.Name] > f.BehindSince {
					f.BehindSince = f.Changed[e.Name]
				}
			}
		}
	}
	return out
}

func (f *flagState) allUnset(envs []flagEnv, prod bool) bool {
	for _, e := range envs {
		if e.Prod == prod && f.Envs[e.Name] != "" && f.Envs[e.Name] != "unset" {
			return false
		}
	}
	return true
}

// prFlagTokens: per pull request (lower-case repo#number), the names its lines use and those it sets in env files.
type prTokens struct {
	tokens   map[string]int
	env      map[string]bool
	declared string // its description: a flag, "-" (none) or "" (nothing said)
}

func prKey(repo string, n int) string { return strings.ToLower(repo) + "#" + strconv.Itoa(n) }

func (s *Server) teamPRTokens(ctx context.Context, teamID int64) map[string]*prTokens {
	out := map[string]*prTokens{}
	rows, err := s.store.DB.QueryContext(ctx, `SELECT repo, number, tokens, env, declared FROM pr_flags WHERE team_id = ? AND error = ''`, teamID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var repo, tok, env, declared string
		var n int
		if rows.Scan(&repo, &n, &tok, &env, &declared) != nil {
			continue
		}
		p := &prTokens{tokens: map[string]int{}, env: map[string]bool{}, declared: declared}
		_ = json.Unmarshal([]byte(tok), &p.tokens)
		var names []string
		_ = json.Unmarshal([]byte(env), &names)
		for _, x := range names {
			p.env[x] = true
		}
		out[prKey(repo, n)] = p
	}
	return out
}

// issuePRs lists each issue's linked pull requests (lower-case repo#number keys).
func (s *Server) issuePRs(ctx context.Context, teamID int64) map[int64][]string {
	out := map[int64][]string{}
	rows, err := s.store.DB.QueryContext(ctx, `SELECT a.issue_id, a.url FROM attachments a JOIN issues i ON i.id = a.issue_id
		WHERE a.kind = 'pull_request' AND i.team_id = ? AND i.deleted_at IS NULL`, teamID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var u string
		if rows.Scan(&id, &u) != nil {
			continue
		}
		if ref, ok := parsePRURL(u); ok {
			out[id] = append(out[id], prKey(ref.fullName(), ref.Number))
		}
	}
	return out
}

// bestFlag picks the flag a set of pull requests is about: among the known
// flags they use, one they add to an env file first, then the most used.
func bestFlag(prs []string, tokens map[string]*prTokens, known map[string]*flagState) string {
	count := map[string]int{}
	inEnv := map[string]bool{}
	for _, k := range prs {
		p := tokens[k]
		if p == nil {
			continue
		}
		for name, n := range p.tokens {
			if known[name] != nil {
				count[name] += n
			}
		}
		for name := range p.env {
			if known[name] != nil {
				inEnv[name] = true
				count[name]++
			}
		}
	}
	best, bestN, bestEnv := "", 0, false
	names := make([]string, 0, len(count))
	for n := range count {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		c, e := count[n], inEnv[n]
		if (e && !bestEnv) || (e == bestEnv && c > bestN) {
			best, bestN, bestEnv = n, c, e
		}
	}
	return best
}

// fillFlags sets each row's flag: set by hand, found in its pull requests (or
// its sub-issues'), else its parent issue's or its epic's, and that flag's state.
func (s *Server) fillFlags(ctx context.Context, teamID int64, rows map[int64]*shipRow) {
	st := s.releaseSettingsOf(ctx, teamID)
	if len(st.FlagEnvs) == 0 || len(rows) == 0 {
		return
	}
	known := s.flagStates(ctx, teamID, st.FlagEnvs)
	tokens := s.teamPRTokens(ctx, teamID)
	prs := s.issuePRs(ctx, teamID)
	for _, x := range rows {
		x.FlagFound = bestFlag(prs[x.ID], tokens, known)
		x.flagSaid = declaredFlag(prs[x.ID], tokens)
	}
	// sub-issues' flags count for their issue
	for _, x := range rows {
		if x.ParentID == nil {
			continue
		}
		if p := rows[*x.ParentID]; p != nil && (p.FlagFound == "" || p.flagSaid == "") {
			var all []string
			for _, c := range rows {
				if c.ParentID != nil && *c.ParentID == p.ID {
					all = append(all, prs[c.ID]...)
				}
			}
			if p.FlagFound == "" {
				if f := bestFlag(all, tokens, known); f != "" {
					p.FlagFound, p.foundFromSubs = f, true
				}
			}
			if p.flagSaid == "" {
				p.flagSaid = declaredFlag(all, tokens)
			}
		}
	}
	// flags set by hand on parents and epics the rows don't hold
	need := map[int64]bool{}
	for _, x := range rows {
		if x.ParentID != nil && rows[*x.ParentID] == nil {
			need[*x.ParentID] = true
		}
		if x.EpicID != nil && rows[*x.EpicID] == nil {
			need[*x.EpicID] = true
		}
	}
	set := map[int64]string{}
	if len(need) > 0 {
		ids := make([]int64, 0, len(need))
		for id := range need {
			ids = append(ids, id)
		}
		b, _ := json.Marshal(ids)
		if r, err := s.store.DB.QueryContext(ctx, `SELECT issue_id, flag_mode, flag FROM issue_ship WHERE issue_id IN (SELECT value FROM json_each(?)) AND flag_mode != ''`, string(b)); err == nil {
			for r.Next() {
				var id int64
				var mode, f string
				if r.Scan(&id, &mode, &f) == nil {
					if mode == "none" {
						f = "-"
					}
					set[id] = f
				}
			}
			r.Close()
		}
	}
	own := func(x *shipRow) (string, string, bool) {
		switch x.FlagMode {
		case "set":
			return x.ownFlag, "set", true
		case "none":
			return "", "none", true
		}
		switch x.flagSaid { // what its pull requests' descriptions say
		case "":
		case "-":
			return "", "pr-none", true
		default:
			return x.flagSaid, "pr-said", true
		}
		if x.FlagFound != "" {
			if x.foundFromSubs {
				return x.FlagFound, "sub-issues", true
			}
			return x.FlagFound, "pr", true
		}
		return "", "", false
	}
	of := func(id int64) (string, bool) { // a parent's or an epic's flag
		if r := rows[id]; r != nil {
			f, _, ok := own(r)
			return f, ok
		}
		f, ok := set[id]
		if f == "-" {
			f = ""
		}
		return f, ok
	}
	for _, x := range rows {
		f, from, ok := own(x)
		if !ok && x.ParentID != nil {
			if pf, pok := of(*x.ParentID); pok {
				f, from, ok = pf, "issue", true
			}
		}
		if !ok && x.EpicID != nil {
			if ef, eok := of(*x.EpicID); eok {
				f, from = ef, "epic"
			}
		}
		if f == "" && from != "none" && from != "pr-none" {
			from = ""
		}
		x.Flag, x.FlagFrom = f, from
		if f != "" {
			if k := known[f]; k != nil {
				x.FlagState = k
			} else {
				x.FlagState = &flagState{Name: f, Envs: map[string]string{}, Changed: map[string]string{}, Dev: "unset", Prod: "unset"}
			}
		}
	}
}

// declaredFlag: what the pull requests' descriptions say ("Feature flag:
// NAME" wins over "none"; "" when none of them says anything).
func declaredFlag(prs []string, tokens map[string]*prTokens) string {
	none := false
	for _, k := range prs {
		p := tokens[k]
		if p == nil {
			continue
		}
		switch p.declared {
		case "":
		case "-":
			none = true
		default:
			return p.declared
		}
	}
	if none {
		return "-"
	}
	return ""
}

// flagOpenIssues: the team's issues not done yet (the Releases lists don't
// hold them) whose flag is known: from their pull requests, set by hand, or
// their epic's. The Feature flags panel lists them with the flag.
func (s *Server) flagOpenIssues(ctx context.Context, teamID int64, rows map[int64]*shipRow) map[int64]*shipRow {
	out := map[int64]*shipRow{}
	r, err := s.store.DB.QueryContext(ctx, `SELECT i.id, `+store.PrefixSQL("i", "t")+`, i.number, i.title, ws.type, ws.name, i.assignee_id, e.id,
		CASE WHEN e.id IS NULL THEN '' ELSE `+store.IdentSQL("e", "t")+` END, COALESCE(e.title, ''), COALESCE(sh.flag_mode, ''), COALESCE(sh.flag, '')
		FROM issues i JOIN teams t ON t.id = i.team_id JOIN workflow_states ws ON ws.id = i.state_id
		LEFT JOIN issue_ship sh ON sh.issue_id = i.id
		LEFT JOIN issues e ON e.id = i.epic_id AND e.team_id = i.team_id AND e.is_epic = 1 AND e.deleted_at IS NULL
		WHERE i.team_id = ? AND i.deleted_at IS NULL AND i.is_epic = 0 AND i.parent_id IS NULL AND ws.type NOT IN ('completed', 'canceled')
		  AND (EXISTS (SELECT 1 FROM attachments a WHERE a.issue_id = i.id AND a.kind = 'pull_request') OR sh.flag_mode = 'set'
		       OR EXISTS (SELECT 1 FROM issue_ship es WHERE es.issue_id = e.id AND es.flag_mode = 'set'))
		LIMIT 2000`, teamID)
	if err != nil {
		return out
	}
	for r.Next() {
		x := &shipRow{}
		var key string
		var num int64
		var assignee, epic sql.NullInt64
		if r.Scan(&x.ID, &key, &num, &x.Title, &x.StateType, &x.StateName, &assignee, &epic, &x.EpicIdent, &x.EpicTitle, &x.FlagMode, &x.ownFlag) != nil {
			continue
		}
		if rows[x.ID] != nil {
			continue
		}
		if x.FlagMode != "set" {
			x.ownFlag = ""
		}
		x.Identifier = key + "-" + strconv.FormatInt(num, 10)
		x.AssigneeID, x.EpicID = nullP(assignee), nullP(epic)
		out[x.ID] = x
	}
	r.Close()
	s.fillFlags(ctx, teamID, out)
	for id, x := range out {
		if x.Flag == "" {
			delete(out, id)
		}
	}
	return out
}

// flagsView: the Feature flags panel — every flag, its values, the issues behind it.
func (s *Server) flagsView(ctx context.Context, teamID int64, st releaseSettings, rows map[int64]*shipRow) map[string]any {
	if len(st.FlagEnvs) == 0 {
		return nil
	}
	type envOut struct {
		flagEnv
		ReadRef string `json:"read_ref"`
		ReadAt  string `json:"read_at"`
		Error   string `json:"error"`
	}
	envs := []envOut{}
	reads := map[string]envOut{}
	if r, err := s.store.DB.QueryContext(ctx, `SELECT env, ref, read_at, error FROM feature_flag_reads WHERE team_id = ?`, teamID); err == nil {
		for r.Next() {
			var e envOut
			if r.Scan(&e.Name, &e.ReadRef, &e.ReadAt, &e.Error) == nil {
				reads[e.Name] = e
			}
		}
		r.Close()
	}
	for _, e := range st.FlagEnvs {
		o := reads[e.Name]
		o.flagEnv = e
		envs = append(envs, o)
	}
	issues := map[string][]int64{}
	next := map[string][]int64{}
	for _, x := range rows {
		if x.Flag != "" && x.ParentID == nil && !x.isEpic {
			issues[x.Flag] = append(issues[x.Flag], x.ID)
			if x.Next {
				next[x.Flag] = append(next[x.Flag], x.ID)
			}
		}
	}
	// issues not done yet with a flag: listed with it too
	type openOut struct {
		ID         int64  `json:"id"`
		Identifier string `json:"identifier"`
		Title      string `json:"title"`
		StateType  string `json:"state_type"`
		StateName  string `json:"state_name"`
		AssigneeID *int64 `json:"assignee_id"`
		EpicIdent  string `json:"epic_identifier,omitempty"`
		EpicTitle  string `json:"epic_title,omitempty"`
		Flag       string `json:"flag"`
		FlagFrom   string `json:"flag_from"`
	}
	open := []openOut{}
	for _, x := range s.flagOpenIssues(ctx, teamID, rows) {
		issues[x.Flag] = append(issues[x.Flag], x.ID)
		open = append(open, openOut{x.ID, x.Identifier, x.Title, x.StateType, x.StateName, x.AssigneeID, x.EpicIdent, x.EpicTitle, x.Flag, x.FlagFrom})
	}
	sort.Slice(open, func(i, j int) bool { return open[i].ID > open[j].ID })
	type flagOut struct {
		*flagState
		Issues []int64 `json:"issues"`
		Next   []int64 `json:"next"` // of its issues, those in the next push
	}
	list := []flagOut{}
	for _, f := range s.flagStates(ctx, teamID, st.FlagEnvs) {
		if f.Dev == "unset" && f.Prod == "unset" {
			continue
		}
		ids := issues[f.Name]
		if ids == nil {
			ids = []int64{}
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] > ids[j] })
		nx := next[f.Name]
		if nx == nil {
			nx = []int64{}
		}
		list = append(list, flagOut{f, ids, nx})
		delete(issues, f.Name)
	}
	// flags the issues name that no env file has (a pull request said so, or set by hand)
	for name, ids := range issues {
		nx := next[name]
		if nx == nil {
			nx = []int64{}
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] > ids[j] })
		list = append(list, flagOut{&flagState{Name: name, Envs: map[string]string{}, Changed: map[string]string{}, Dev: "unset", Prod: "unset"}, ids, nx})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return map[string]any{"envs": envs, "list": list, "open": open}
}

// ---------- the flags a pull request touches ----------

// readPRFlags reads, for the team's pull requests not read yet (newest issues
// first, at most limit), which upper-case names their added lines use.
func (s *Server) readPRFlags(ctx context.Context, team *store.Team, limit int) {
	st := s.releaseSettingsOf(ctx, team.ID)
	tok := s.store.TeamGitHubToken(ctx, team.ID)
	if !st.Enabled || tok == "" || len(st.FlagEnvs) == 0 {
		return
	}
	rows, err := s.store.DB.QueryContext(ctx, `SELECT a.url, MAX(a.state IN ('merged', 'closed')) FROM attachments a JOIN issues i ON i.id = a.issue_id
		WHERE a.kind = 'pull_request' AND i.team_id = ? AND i.deleted_at IS NULL AND a.url LIKE 'https://github.com/%'
		  AND (i.completed_at IS NULL OR i.completed_at >= ?)
		GROUP BY a.url ORDER BY MAX(a.id) DESC LIMIT 2000`, team.ID, st.Since)
	if err != nil {
		return
	}
	var urls []string
	finished := map[string]bool{} // merged or closed: what it says won't change
	for rows.Next() {
		var u string
		var fin bool
		if rows.Scan(&u, &fin) == nil {
			urls = append(urls, u)
			if ref, ok := parsePRURL(u); ok && fin {
				finished[prKey(ref.fullName(), ref.Number)] = true
			}
		}
	}
	rows.Close()
	// read already: a finished one for good, an open one for a day (its
	// description may get its "Feature flag:" line later), a failed one for a day
	done := map[string]bool{}
	dayAgo := time.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339Nano)
	if r, err := s.store.DB.QueryContext(ctx, `SELECT repo, number, error = '' AND body_read = 1, read_at > ? FROM pr_flags WHERE team_id = ?`, dayAgo, team.ID); err == nil {
		for r.Next() {
			var repo string
			var n int
			var ok, recent bool
			if r.Scan(&repo, &n, &ok, &recent) == nil {
				k := prKey(repo, n)
				done[k] = recent || (ok && finished[k])
			}
		}
		r.Close()
	}
	read := 0
	for _, u := range urls {
		ref, ok := parsePRURL(u)
		if !ok || done[prKey(ref.fullName(), ref.Number)] {
			continue
		}
		done[prKey(ref.fullName(), ref.Number)] = true
		if read >= limit || ctx.Err() != nil {
			return
		}
		read++
		toks, env, err := prChangedNames(ctx, tok, ref.fullName(), ref.Number)
		declared, bodyRead := "", 0
		if err == nil { // its description (failing that, read again in a day)
			var pr struct {
				Body string `json:"body"`
			}
			if githubGet(ctx, tok, fmt.Sprintf("/repos/%s/pulls/%d", ref.fullName(), ref.Number), &pr) == nil {
				declared, bodyRead = parseDeclaredFlag(pr.Body), 1
			}
		}
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		tb, _ := json.Marshal(toks)
		eb, _ := json.Marshal(env)
		_, _ = s.store.DB.ExecContext(ctx, `INSERT INTO pr_flags (team_id, repo, number, tokens, env, read_at, error, declared, body_read) VALUES (?,?,?,?,?,?,?,?,?)
			ON CONFLICT(team_id, repo, number) DO UPDATE SET tokens = excluded.tokens, env = excluded.env, read_at = excluded.read_at, error = excluded.error,
			declared = excluded.declared, body_read = excluded.body_read`,
			team.ID, ref.fullName(), ref.Number, string(tb), string(eb), store.Now(), msg, declared, bodyRead)
	}
}

// prChangedNames reads a pull request's changed files: the upper-case names
// (NAME_LIKE_THIS) on its added lines with how many lines use each, and the
// names it sets in env files.
func prChangedNames(ctx context.Context, tok, repo string, number int) (map[string]int, []string, error) {
	tokens := map[string]int{}
	envSet := map[string]bool{}
	for page := 1; page <= 3; page++ {
		var files []struct {
			Filename string `json:"filename"`
			Patch    string `json:"patch"`
		}
		if err := githubGet(ctx, tok, fmt.Sprintf("/repos/%s/pulls/%d/files?per_page=100&page=%d", repo, number, page), &files); err != nil {
			return nil, nil, err
		}
		for _, f := range files {
			isEnv := envFileRe.MatchString(f.Filename)
			for _, l := range strings.Split(f.Patch, "\n") {
				if !strings.HasPrefix(l, "+") || strings.HasPrefix(l, "+++") {
					continue
				}
				l = l[1:]
				if isEnv {
					if m := envSetLineRe.FindStringSubmatch(l); m != nil {
						envSet[m[1]] = true
					}
				}
				seen := map[string]bool{}
				for _, t := range upperTokenRe.FindAllString(l, -1) {
					if !seen[t] && (len(tokens) < 600 || tokens[t] > 0) {
						seen[t] = true
						tokens[t]++
					}
				}
			}
		}
		if len(files) < 100 {
			break
		}
	}
	env := make([]string, 0, len(envSet))
	for n := range envSet {
		env = append(env, n)
	}
	sort.Strings(env)
	return tokens, env, nil
}
