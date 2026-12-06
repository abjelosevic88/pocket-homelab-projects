package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// Explain (Code with Pocket AI → Explain): Pocket AI explains the issue in
// plain words in the background, no conversation opens. When its answer is
// there, it becomes the person's private note about the issue in Pocket
// Notes (the issue's link in it makes it one, so it shows under Notes on
// the issue page). The conversation stays for follow-up questions.

// explainSaving keeps two polls from saving the same answer twice.
var explainSaving sync.Map // draft id → struct{}

// explainNote saves a finished Explain's answer as a note and returns the
// note's address; "" while the conversation is still at it (or waits for
// the person: they open it from the issue).
func (s *Server) explainNote(ctx context.Context, ai *sibling, draftID, ident, title, page, folder string) (string, error) {
	if _, busy := explainSaving.LoadOrStore(draftID, struct{}{}); busy {
		return "", nil
	}
	defer explainSaving.Delete(draftID)
	var ans struct {
		Status string `json:"status"`
		Answer string `json:"answer"`
	}
	if err := ai.call(ctx, http.MethodGet, "/api/v1/link/drafts/"+url.PathEscape(draftID)+"/answer", nil, &ans); err != nil {
		return "", err
	}
	text := strings.TrimSpace(ans.Answer)
	if ans.Status != "idle" || text == "" {
		return "", nil
	}
	app, _ := pocketApp("notes")
	nb, err := s.siblingFor(ctx, userFrom(ctx), app.only("notes:write"))
	if err != nil {
		return "", errors.New("Pocket Notes: " + err.Error())
	}
	var n struct {
		ID flexID `json:"id"`
	}
	body := map[string]string{"title": ident + " explained", "category": folder,
		"content": text + "\n\n---\n" + issueNoteLink(ident, title, page)}
	if err := nb.call(ctx, http.MethodPost, "/api/v1/notes", body, &n); err != nil {
		return "", errors.New(siblingErr("Pocket Notes", err))
	}
	if n.ID == "" {
		return "", errors.New("Pocket Notes made no note")
	}
	return nb.public + "/note/" + string(n.ID), nil
}
