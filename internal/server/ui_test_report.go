package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/abjelosevic88/pocket-homelab-projects/internal/store"
)

// A UI test's report (a page with pictures and logs) lives on the test
// machine, which most of the team cannot reach. Pocket AI can read its files,
// so the report is served from here:
//
//   - GET /api/v1/issues/{ref}/deploy/{id}/report (signed in, may read the
//     issue) answers with a redirect to
//   - GET /uitest/{pass}/{file…}, which needs no session: the pass is signed
//     by this server, names the run and stops working after a day, so the
//     links and pictures inside the report work without cookies.
//
// The report's pages are another machine's HTML: they are always sent
// sandboxed (no scripts, no access to this app) and never guessed at.

const reportPassFor = 24 * time.Hour

func reportMAC(secret []byte, testID, deployID, exp int64) string {
	m := hmac.New(sha256.New, secret)
	fmt.Fprintf(m, "uitest-report:%d:%d:%d", testID, deployID, exp)
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// signReport makes the pass for a run's report, good until exp.
func signReport(secret []byte, testID, deployID int64, exp time.Time) string {
	e := exp.Unix()
	return fmt.Sprintf("%d.%d.%d.%s", testID, deployID, e, reportMAC(secret, testID, deployID, e))
}

// openReportPass checks a pass: the run it names, or false when it was
// changed, is not one of ours or has run out.
func openReportPass(secret []byte, pass string, now time.Time) (testID, deployID int64, ok bool) {
	parts := strings.Split(pass, ".")
	if len(parts) != 4 {
		return 0, 0, false
	}
	testID, err1 := strconv.ParseInt(parts[0], 10, 64)
	deployID, err2 := strconv.ParseInt(parts[1], 10, 64)
	exp, err3 := strconv.ParseInt(parts[2], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || testID <= 0 || deployID <= 0 {
		return 0, 0, false
	}
	if !hmac.Equal([]byte(parts[3]), []byte(reportMAC(secret, testID, deployID, exp))) {
		return 0, 0, false
	}
	if now.Unix() >= exp {
		return 0, 0, false
	}
	return testID, deployID, true
}

// reportPassUntil: a day from now, rounded up to the hour, so the pictures
// of one report keep the same address for a while (and the browser its copies).
func reportPassUntil(now time.Time) time.Time {
	return now.Truncate(time.Hour).Add(time.Hour + reportPassFor)
}

// cleanReportPath checks a file's path inside a report: relative, no way up.
func cleanReportPath(p string) (string, bool) {
	if len(p) > 1024 || strings.ContainsAny(p, "\\\x00") || strings.HasPrefix(p, "/") {
		return "", false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", false
		}
	}
	return p, true
}

func escapeReportPath(p string) string {
	segs := strings.Split(p, "/")
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	return strings.Join(segs, "/")
}

func (s *Server) reportSecret(ctx context.Context) ([]byte, error) {
	s.reportMu.Lock()
	defer s.reportMu.Unlock()
	if s.reportKey == nil {
		k, err := s.store.SigningSecret(ctx, "uitest")
		if err != nil {
			return nil, err
		}
		s.reportKey = k
	}
	return s.reportKey, nil
}

// handleUITestReport sends someone who may read the issue to the report of
// one of its UI tests (?path= names a file of it, e.g. a picture).
func (s *Server) handleUITestReport(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	is, err := s.loadIssue(r, s.accessOf(r), chi.URLParam(r, "ref"), needRead)
	if err != nil {
		s.fail(w, err, "issue")
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad deploy id")
		return
	}
	t, err := s.store.UITestOfDeploy(ctx, is.ID, id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "this issue has no UI test with that number")
		return
	}
	file, ok := cleanReportPath(r.URL.Query().Get("path"))
	if !ok {
		writeErr(w, http.StatusBadRequest, "that is not a file of the report")
		return
	}
	secret, err := s.reportSecret(ctx)
	if err != nil {
		s.fail(w, err, "report")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, "/uitest/"+signReport(secret, t.ID, t.DeployID, reportPassUntil(time.Now()))+"/"+escapeReportPath(file), http.StatusFound)
}

// reportHeaders go on everything served under /uitest/.
func reportHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", "sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "private, max-age=3600")
}

func reportGone(w http.ResponseWriter, status int, msg string) {
	reportHeaders(w)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, msg+"\n")
}

// handleUITestFile serves one file of a report to whoever holds a pass for it.
func (s *Server) handleUITestFile(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	secret, err := s.reportSecret(ctx)
	if err != nil {
		reportGone(w, http.StatusInternalServerError, "The report can't be opened right now.")
		return
	}
	pass := chi.URLParam(r, "pass")
	testID, deployID, ok := openReportPass(secret, pass, time.Now())
	if !ok {
		reportGone(w, http.StatusForbidden, "This link to the report has run out. Open the report from the issue again.")
		return
	}
	rest, found := strings.CutPrefix(r.URL.Path, "/uitest/"+pass)
	if !found || rest == "" {
		// the folder itself, so the report's own links work
		reportHeaders(w)
		http.Redirect(w, r, "/uitest/"+pass+"/", http.StatusFound)
		return
	}
	file, ok := cleanReportPath(strings.TrimPrefix(rest, "/"))
	if !ok {
		reportGone(w, http.StatusBadRequest, "That is not a file of the report.")
		return
	}
	t, err := s.store.GetUITest(ctx, testID)
	if err != nil || t.DeployID != deployID {
		reportGone(w, http.StatusNotFound, "This report is no longer there.")
		return
	}
	u, err := s.uiTestUser(ctx, t)
	if err != nil {
		reportGone(w, http.StatusBadGateway, "The report can't be read: Pocket AI is not connected.")
		return
	}
	sb, err := s.siblingFor(ctx, u, aiApp)
	if err != nil {
		reportGone(w, http.StatusBadGateway, "The report can't be read: Pocket AI is not connected.")
		return
	}
	res, err := sb.open(ctx, "/api/v1/link/deploys/"+strconv.FormatInt(t.DeployID, 10)+"/file?"+url.Values{"path": {file}}.Encode())
	if err != nil {
		reportGone(w, http.StatusBadGateway, "The report can't be read from Pocket AI right now.")
		return
	}
	defer res.Body.Close()
	switch {
	case res.StatusCode == http.StatusOK:
	case res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusMethodNotAllowed:
		// an older Pocket AI, or a run that kept no files: its report on the test machine, when it has one
		if (file == "" || file == "index.html") && (strings.HasPrefix(t.URL, "https://") || strings.HasPrefix(t.URL, "http://")) {
			reportHeaders(w)
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, t.URL, http.StatusFound)
			return
		}
		reportGone(w, http.StatusNotFound, "This file of the report is not there.")
		return
	default:
		reportGone(w, http.StatusBadGateway, "The report can't be read from Pocket AI right now.")
		return
	}
	reportHeaders(w)
	ct := res.Header.Get("Content-Type")
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	if n := res.Header.Get("Content-Length"); n != "" && res.Header.Get("Content-Encoding") == "" {
		w.Header().Set("Content-Length", n)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, res.Body)
}

// handleRemoteReport: the report of a UI test on a connected instance. That
// instance answers with its own pass; the browser is sent there directly (the
// pass needs no session over there).
func (s *Server) handleRemoteReport(w http.ResponseWriter, r *http.Request) {
	rem := remoteFrom(r.Context())
	path := "/api/v1/issues/" + url.PathEscape(chi.URLParam(r, "ref")) + "/deploy/" + url.PathEscape(chi.URLParam(r, "id")) + "/report"
	if q := r.URL.Query().Get("path"); q != "" {
		path += "?" + url.Values{"path": {q}}.Encode()
	}
	loc, err := s.remoteRedirect(r.Context(), rem, path)
	if err != nil {
		s.fail(w, err, "report")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	http.Redirect(w, r, loc, http.StatusFound)
}

// remoteRedirect asks the other instance for path as the person and returns
// where it sends them, as a full address.
func (s *Server) remoteRedirect(ctx context.Context, rem *store.Remote, path string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rem.URL+path, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+rem.Token)
	req.Header.Set("X-Pocket-Source", "projects-remote")
	client := &http.Client{Transport: remoteTransport(rem.Proxy), CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return "", remoteError{status: http.StatusBadGateway, msg: rem.Host() + " can't be reached from this server right now"}
	}
	defer res.Body.Close()
	if res.StatusCode < 300 || res.StatusCode >= 400 {
		msg := rem.Host() + " has no report for this UI test"
		if res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusForbidden {
			return "", remoteError{status: res.StatusCode, msg: msg}
		}
		return "", remoteError{status: http.StatusBadGateway, msg: msg}
	}
	base, err := url.Parse(rem.URL)
	if err != nil {
		return "", err
	}
	loc, err := base.Parse(res.Header.Get("Location"))
	if err != nil || (loc.Scheme != "https" && loc.Scheme != "http") {
		return "", remoteError{status: http.StatusBadGateway, msg: rem.Host() + " answered with an address that can't be opened"}
	}
	return loc.String(), nil
}
