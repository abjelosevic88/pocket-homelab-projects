package store

import (
	"context"
	"strings"
)

// Sticky is a person's own note on an issue: where it stands for them.
// Nobody else sees it.
type Sticky struct {
	Body      string `json:"body"`
	Color     string `json:"color"` // yellow | green | blue | red | gray
	UpdatedAt string `json:"updated_at"`
}

// StickyColors are the colours a sticky note can have; the first is the default.
var StickyColors = []string{"yellow", "green", "blue", "red", "gray"}

// StickyColor returns c if it is a known colour, else the default.
func StickyColor(c string) string {
	for _, k := range StickyColors {
		if c == k {
			return c
		}
	}
	return StickyColors[0]
}

// Sticky returns the person's note on an issue, or nil.
func (s *Store) Sticky(ctx context.Context, issueID, userID int64) *Sticky {
	var st Sticky
	err := s.DB.QueryRowContext(ctx, `SELECT body, color, updated_at FROM issue_stickies WHERE issue_id = ? AND user_id = ?`, issueID, userID).
		Scan(&st.Body, &st.Color, &st.UpdatedAt)
	if err != nil {
		return nil
	}
	return &st
}

// SetSticky saves the person's note on an issue; an empty body removes it.
func (s *Store) SetSticky(ctx context.Context, issueID, userID int64, body, color string) (*Sticky, error) {
	body = strings.TrimSpace(body)
	if body == "" {
		_, err := s.DB.ExecContext(ctx, `DELETE FROM issue_stickies WHERE issue_id = ? AND user_id = ?`, issueID, userID)
		return nil, err
	}
	st := &Sticky{Body: body, Color: StickyColor(color), UpdatedAt: Now()}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO issue_stickies (issue_id, user_id, body, color, updated_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (issue_id, user_id) DO UPDATE SET body = excluded.body, color = excluded.color, updated_at = excluded.updated_at`,
		issueID, userID, st.Body, st.Color, st.UpdatedAt)
	if err != nil {
		return nil, err
	}
	return st, nil
}
