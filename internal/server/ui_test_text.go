package server

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// What a UI test is told about the issue it tests (ref_text of Pocket AI's
// deploys): the issue as compact Markdown, so the test can say what the
// change is for and check it against what was asked.

// refTextMax caps the text (Pocket AI takes 64 KB).
const refTextMax = 60 << 10

type refText struct {
	Identifier, Title, State string
	Labels                   []string
	Description              string
	DoneWhen                 string // its own, when it is an epic
	Subs                     []refSub
	Epic                     *refEpic
	PRs                      []refPR
	PRsTitle                 string // the pull requests' heading ("Open pull requests" when empty)
}

type refSub struct {
	Identifier, Title, State string
	Done                     bool
}

type refEpic struct{ Identifier, Title, DoneWhen string }

type refPR struct{ Title, URL, Branch, State, Body string }

var (
	mdImageRe   = regexp.MustCompile(`!\[[^\]]*\]\s*(\([^)]*\)|\[[^\]]*\])`)
	htmlImageRe = regexp.MustCompile(`(?is)<img\b[^>]*>`)
	dataURIRe   = regexp.MustCompile(`data:[a-zA-Z0-9.+/-]+;base64,[A-Za-z0-9+/=]+`)
	blankRunRe  = regexp.MustCompile(`\n{3,}`)
)

// noImages drops pictures from Markdown (the test reads text only).
func noImages(md string) string {
	md = mdImageRe.ReplaceAllString(md, "")
	md = htmlImageRe.ReplaceAllString(md, "")
	md = dataURIRe.ReplaceAllString(md, "")
	md = strings.ReplaceAll(md, "\r\n", "\n")
	return strings.TrimSpace(blankRunRe.ReplaceAllString(md, "\n\n"))
}

// cutText shortens s to at most max bytes, on a character boundary.
func cutText(s string, max int) string {
	const mark = "\n…(cut)"
	if len(s) <= max {
		return s
	}
	n := max - len(mark)
	if n <= 0 {
		return ""
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return strings.TrimRight(s[:n], " \n") + mark
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// buildRefText writes the issue out; never longer than refTextMax.
func buildRefText(in refText) string {
	var head, tail strings.Builder
	head.WriteString("# " + in.Identifier + " " + oneLine(in.Title) + "\n")
	meta := []string{}
	if in.State != "" {
		meta = append(meta, "State: "+in.State)
	}
	if len(in.Labels) > 0 {
		meta = append(meta, "Labels: "+strings.Join(in.Labels, ", "))
	}
	if len(meta) > 0 {
		head.WriteString(strings.Join(meta, " · ") + "\n")
	}

	if dw := strings.TrimSpace(in.DoneWhen); dw != "" {
		tail.WriteString("\n## Done when\n" + cutText(noImages(dw), 4<<10) + "\n")
	}
	if len(in.Subs) > 0 {
		tail.WriteString("\n## Sub-issues\n")
		for i, sub := range in.Subs {
			if i == 100 {
				tail.WriteString("- …and more\n")
				break
			}
			box := "[ ]"
			if sub.Done {
				box = "[x]"
			}
			tail.WriteString("- " + box + " " + sub.Identifier + " " + oneLine(sub.Title))
			if sub.State != "" {
				tail.WriteString(" (" + sub.State + ")")
			}
			tail.WriteString("\n")
		}
	}
	if e := in.Epic; e != nil {
		tail.WriteString("\n## Epic\n" + strings.TrimSpace(e.Identifier+" "+oneLine(e.Title)) + "\n")
		if dw := strings.TrimSpace(e.DoneWhen); dw != "" {
			tail.WriteString("Done when: " + cutText(noImages(dw), 4<<10) + "\n")
		}
	}
	if len(in.PRs) > 0 {
		tail.WriteString("\n## " + firstNonEmpty(in.PRsTitle, "Open pull requests") + "\n")
		for i, pr := range in.PRs {
			if i == 10 {
				break
			}
			line := "- " + oneLine(pr.Title)
			if pr.Branch != "" {
				line += " (branch `" + pr.Branch + "`)"
			}
			if pr.State == "draft" || (in.PRsTitle != "" && pr.State != "" && pr.State != "open") {
				line += " (" + pr.State + ")"
			}
			if pr.URL != "" {
				line += " " + pr.URL
			}
			tail.WriteString(line + "\n")
			if body := noImages(pr.Body); body != "" {
				tail.WriteString("\n" + cutText(body, 6<<10) + "\n\n")
			}
		}
	}

	// the description takes what is left
	rest := tail.String()
	if len(rest) > refTextMax/2 {
		rest = cutText(rest, refTextMax/2) + "\n"
	}
	out := head.String()
	if desc := noImages(in.Description); desc != "" {
		const title = "\n## Description\n"
		room := refTextMax - len(out) - len(rest) - len(title) - 1
		if d := cutText(desc, room); d != "" {
			out += title + d + "\n"
		}
	}
	return cutText(out+rest, refTextMax)
}

// uiTestRefText gathers the issue for buildRefText (teamIDs: the teams whose
// sub-issues the person starting the test may see).
func (s *Server) uiTestRefText(ctx context.Context, is *store.Issue, teamIDs []int64) string {
	return buildRefText(s.issueRefText(ctx, is, teamIDs, false))
}

// issueRefText gathers the issue; allPRs: its merged and closed pull requests
// too (a UI test reads only the open ones).
func (s *Server) issueRefText(ctx context.Context, is *store.Issue, teamIDs []int64, allPRs bool) refText {
	in := refText{Identifier: is.Identifier, Title: is.Title, Description: is.Description}
	if allPRs {
		in.PRsTitle = "Pull requests"
	}
	if st, err := s.store.GetState(ctx, is.StateID); err == nil {
		in.State = st.Name
	}
	if len(is.LabelIDs) > 0 {
		if labels, err := s.store.TeamLabels(ctx, is.TeamID); err == nil {
			for _, id := range is.LabelIDs {
				for _, l := range labels {
					if l.ID == id {
						in.Labels = append(in.Labels, l.Name)
					}
				}
			}
		}
	}
	if is.SubTotal > 0 && len(teamIDs) > 0 {
		subs, _, _ := s.store.ListIssues(ctx, store.IssueFilter{ParentID: is.ID, AllowedTeamIDs: teamIDs, Archived: "include", Sort: "number", Limit: 200})
		names := map[int64]string{}
		if states, err := s.store.StatesOf(ctx, teamIDs); err == nil {
			for _, st := range states {
				names[st.ID] = st.Name
			}
		}
		for _, sub := range subs {
			in.Subs = append(in.Subs, refSub{Identifier: sub.Identifier, Title: sub.Title, State: names[sub.StateID], Done: sub.StateType == "completed"})
		}
	}
	if is.IsEpic {
		if p, err := s.store.EpicPlanOf(ctx, is.ID); err == nil {
			in.DoneWhen = p.DoneWhen
		}
	}
	if is.EpicID != nil {
		e := &refEpic{Identifier: is.EpicIdentifier, Title: is.EpicTitle}
		if p, err := s.store.EpicPlanOf(ctx, *is.EpicID); err == nil {
			e.DoneWhen = p.DoneWhen
		}
		in.Epic = e
	}
	if atts, err := s.store.Attachments(ctx, is.ID, 0); err == nil {
		for i := len(atts) - 1; i >= 0; i-- { // newest first
			a := atts[i]
			if a.Kind != "pull_request" || (!allPRs && a.State != "open" && a.State != "draft") {
				continue
			}
			var meta struct {
				Branch string `json:"branch"`
				Body   string `json:"body"` // only when a source stored the description
			}
			_ = json.Unmarshal(a.Meta, &meta)
			in.PRs = append(in.PRs, refPR{Title: a.Title, URL: a.URL, Branch: meta.Branch, State: a.State, Body: meta.Body})
		}
	}
	return in
}
