package server

// Ticket letters: an epic, or a project within a team, can have its own
// short letters in front of its issues' numbers instead of the team key
// ("CH-1185", not "WEB-1185"). The store keeps them (store/letters.go); here
// are the endpoints, the suggestion from a name and what follows a change.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
	"github.com/go-chi/chi/v5"
)

func (s *Server) lettersRoutes(r chi.Router) {
	r.Put("/teams/{ref}/letters", s.handleSetLetters)
	r.Get("/teams/{ref}/letters/suggest", s.handleSuggestLetters)
}

// lettersNoise are words a name's letters skip ("Build the new checkout for
// shops" is about the checkout and the shops).
var lettersNoise = map[string]bool{"A": true, "AN": true, "THE": true, "OF": true, "TO": true, "FOR": true, "AND": true, "IN": true, "ON": true,
	"WITH": true, "AT": true, "BY": true, "FROM": true, "OUR": true, "ALL": true, "NEW": true, "FIRST": true, "NEXT": true,
	"BUILD": true, "RELEASE": true, "MAKE": true, "CREATE": true, "FIX": true, "ADD": true, "UNLOCK": true, "PUBLISH": true, "SIGN": true, "OFF": true, "UP": true, "SET": true}

// lettersCandidates are letters a name could get, the likeliest first.
func lettersCandidates(name string) []string {
	var words []string
	for _, w := range strings.FieldsFunc(strings.ToUpper(name), func(r rune) bool { return !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') }) {
		if w[0] >= 'A' && w[0] <= 'Z' {
			words = append(words, w)
		}
	}
	var main []string
	for _, w := range words {
		if !lettersNoise[w] {
			main = append(main, w)
		}
	}
	if len(main) == 0 {
		main = words
	}
	if len(main) == 0 {
		return nil
	}
	var out []string
	add := func(v string) {
		if len(v) > 5 {
			v = v[:5]
		}
		if store.LettersRe.MatchString(v) {
			for _, o := range out {
				if o == v {
					return
				}
			}
			out = append(out, v)
		}
	}
	cut := func(w string, n int) string {
		if len(w) > n {
			return w[:n]
		}
		return w
	}
	first := main[0]
	if len(main) > 1 {
		initials := ""
		for _, w := range main {
			initials += w[:1]
		}
		add(cut(initials, 3))
		add(cut(initials, 2))
		add(cut(initials, 4))
	}
	add(cut(first, 2))
	add(cut(first, 3))
	add(cut(first, 4))
	if len(main) > 1 {
		add(first[:1] + cut(main[1], 2))
	}
	base := cut(first, 2)
	if len(out) > 0 {
		base = out[0]
	}
	for i := 2; i <= 9 && len(base) >= 1; i++ {
		add(cut(base, 4) + strconv.Itoa(i))
	}
	return out
}

// suggestLetters proposes free letters for a name ("Checkout" → CH, or CHE
// when CH is taken); "" when it finds none.
func (s *Server) suggestLetters(ctx context.Context, name string) string {
	for _, c := range lettersCandidates(name) {
		if !s.store.LettersInUse(ctx, c) {
			return c
		}
	}
	return ""
}

func (s *Server) handleSuggestLetters(w http.ResponseWriter, r *http.Request) {
	if _, err := s.loadTeam(r, s.accessOf(r), chi.URLParam(r, "ref"), needRead); err != nil {
		s.fail(w, err, "team")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"letters": s.suggestLetters(r.Context(), r.URL.Query().Get("name"))})
}

// lettersErr puts a refused choice of letters in plain words, with free
// letters to take instead.
func (s *Server) lettersErr(ctx context.Context, err error, name string) error {
	var taken *store.LettersTakenError
	if !errors.As(err, &taken) {
		if errors.Is(err, store.ErrConflict) || errors.Is(err, store.ErrNotFound) {
			return err
		}
		return badRequest(err.Error())
	}
	msg := "The letters " + taken.Letters + " are already used by another team."
	switch {
	case taken.TeamKey:
		msg = taken.Letters + " is the key of a team."
	case taken.By.EpicID != nil:
		msg = taken.Letters + " already stands for an epic of this team."
		if refs, _ := s.store.IssueRefs(ctx, []int64{*taken.By.EpicID}); refs[*taken.By.EpicID].Title != "" {
			msg = taken.Letters + " already stands for the epic " + refs[*taken.By.EpicID].Title + "."
		}
	case taken.By.ProjectID != nil:
		msg = taken.Letters + " already stands for a project of this team."
		if p, err := s.store.GetProject(ctx, *taken.By.ProjectID); err == nil {
			msg = taken.Letters + " already stands for the project " + p.Name + "."
		}
	}
	for _, c := range append(lettersCandidates(name), lettersCandidates(taken.Letters)...) {
		if c != taken.Letters && !s.store.LettersInUse(ctx, c) {
			msg += " " + c + " is free."
			break
		}
	}
	return lettersTaken{msg}
}

// lettersTaken is a 409 with its own words.
type lettersTaken struct{ msg string }

func (e lettersTaken) Error() string { return e.msg }

// checkLetters refuses letters the team can't give the epic (nil: a new one).
func (s *Server) checkLetters(ctx context.Context, teamID int64, epicID *int64, letters, name string) error {
	if strings.TrimSpace(letters) == "" {
		return nil
	}
	if err := s.store.LettersFree(ctx, teamID, epicID, nil, letters); err != nil {
		return s.lettersErr(ctx, err, name)
	}
	return nil
}

// setEpicLetters gives an epic its letters ("" takes them away), notes it in
// the epic's history and tells the team: every issue of the epic reads
// differently now.
func (s *Server) setEpicLetters(ctx context.Context, who actor, epic *store.Issue, letters string) error {
	letters = strings.ToUpper(strings.TrimSpace(letters))
	if letters == epic.Letters {
		return nil
	}
	if letters != "" && !epic.IsEpic {
		return badRequest("only an epic has letters of its own; an issue takes its epic's or its project's")
	}
	if err := s.store.SetEpicLetters(ctx, epic.TeamID, epic.ID, letters); err != nil {
		return s.lettersErr(ctx, err, epic.Title)
	}
	_, _ = s.store.DB.ExecContext(ctx, `INSERT INTO history (issue_id, actor_id, actor_app, field, from_value, to_value, from_label, to_label) VALUES (?, ?, ?, 'letters', ?, ?, ?, ?)`,
		epic.ID, who.idPtr(), who.app, epic.Letters, letters, epic.Letters, letters)
	s.lettersChanged(ctx, who, epic.TeamID)
	return nil
}

// lettersChanged: the team's issues read differently, so everyone's lists
// and pickers load again.
func (s *Server) lettersChanged(ctx context.Context, who actor, teamID int64) {
	for _, kind := range []string{"team", "epic", "issue"} {
		s.send(context.WithoutCancel(ctx), change{Kind: kind, TeamIDs: []int64{teamID}, ActorID: who.id})
	}
}

// handleSetLetters gives an epic, or a project within this team, its letters
// ({"epic": id or identifier | "project_id": n, "letters": "CH"}; "" takes
// them away). Answers the team's letters.
func (s *Server) handleSetLetters(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Epic      json.RawMessage `json:"epic"`
		ProjectID int64           `json:"project_id"`
		Letters   string          `json:"letters"`
	}
	if err := decode(r, &in); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json")
		return
	}
	ctx := r.Context()
	a := s.accessOf(r)
	t, err := s.loadTeam(r, a, chi.URLParam(r, "ref"), needWrite)
	if err != nil {
		s.fail(w, err, "team")
		return
	}
	who := s.actorOf(r)
	epicRef := strings.Trim(strings.TrimSpace(string(in.Epic)), `"`)
	switch {
	case epicRef != "" && epicRef != "null" && epicRef != "0":
		id, err := s.issueID(ctx, epicRef)
		if err != nil {
			s.fail(w, badRequest("unknown epic"), "letters")
			return
		}
		epic, err := s.store.GetIssue(ctx, id, a.uid)
		if err != nil || epic.TeamID != t.ID || epic.DeletedAt != nil || !epic.IsEpic {
			s.fail(w, badRequest("that is not an epic of "+t.Name), "letters")
			return
		}
		if err := s.setEpicLetters(ctx, who, epic, in.Letters); err != nil {
			s.failLetters(w, err)
			return
		}
	case in.ProjectID > 0:
		p, err := s.store.GetProject(ctx, in.ProjectID)
		inTeam := false
		for _, id := range s.store.ProjectTeamIDs(ctx, in.ProjectID) {
			inTeam = inTeam || id == t.ID
		}
		if err != nil || !inTeam {
			s.fail(w, badRequest("that is not a project of "+t.Name), "letters")
			return
		}
		if err := s.store.SetProjectLetters(ctx, t.ID, p.ID, in.Letters); err != nil {
			s.failLetters(w, s.lettersErr(ctx, err, p.Name))
			return
		}
		s.lettersChanged(ctx, who, t.ID)
	default:
		writeErr(w, http.StatusBadRequest, "say the epic or the project the letters are for")
		return
	}
	list, _ := s.store.TeamLetters(ctx, t.ID)
	writeJSON(w, http.StatusOK, map[string]any{"letters": list})
}

func (s *Server) failLetters(w http.ResponseWriter, err error) {
	var taken lettersTaken
	if errors.As(err, &taken) {
		writeErr(w, http.StatusConflict, taken.msg)
		return
	}
	s.fail(w, err, "letters")
}
