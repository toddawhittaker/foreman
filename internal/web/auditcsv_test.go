package web

import (
	"encoding/csv"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/store"
)

func (hn *harness) auditCSV(c *http.Cookie, query string) [][]string {
	hn.t.Helper()
	path := auditCSVPath()
	if query != "" {
		path += "?" + query
	}
	rec := hn.get(path, withCookie(c))
	if rec.Code != http.StatusOK {
		hn.t.Fatalf("GET %s: %d\n%s", path, rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
		hn.t.Errorf("Content-Type %q, want text/csv", ct)
	}
	if cd := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(cd, "attachment;") {
		hn.t.Errorf("Content-Disposition %q, want an attachment", cd)
	}
	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(rec.Body.String(), "\ufeff"))).ReadAll()
	if err != nil {
		hn.t.Fatal(err)
	}
	return rows
}

// The export holds every entry the filters match, not one page, newest
// first, with the page's columns (SPEC 12.9).
func TestAuditCSVExportsTheFilteredView(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	var entries []store.AuditEntry
	for i := 0; i < auditCSVBatch+20; i++ {
		entries = append(entries, store.AuditEntry{Username: "bob", Action: "stop", WorldID: "gone", Detail: "n" + strconv.Itoa(i)})
	}
	entries = append(entries, store.AuditEntry{Username: "alice", Action: "start", Detail: "other"})
	hn.addAudit(entries...)

	if rec := hn.get(auditCSVPath()); rec.Code != http.StatusSeeOther {
		t.Errorf("signed out: %d, want a redirect to sign in", rec.Code)
	}
	rows := hn.auditCSV(c, "user=bob&action=stop")
	if want := []string{"Time", "User", "API token", "Action", "World", "Detail"}; strings.Join(rows[0], "|") != strings.Join(want, "|") {
		t.Errorf("header %q, want %q", rows[0], want)
	}
	rows = rows[1:]
	if len(rows) != auditCSVBatch+20 {
		t.Fatalf("%d rows, want %d", len(rows), auditCSVBatch+20)
	}
	if rows[0][5] != "n"+strconv.Itoa(auditCSVBatch+19) || rows[len(rows)-1][5] != "n0" {
		t.Errorf("first %q, last %q: not every entry newest first", rows[0][5], rows[len(rows)-1][5])
	}
	if rows[0][1] != "bob" || rows[0][3] != "Server stopped" || !strings.Contains(rows[0][4], "gone") {
		t.Errorf("row %q lacks the user, the action in words or the deleted world", rows[0])
	}
	if !regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$`).MatchString(rows[0][0]) {
		t.Errorf("time %q is not RFC 3339 in UTC", rows[0][0])
	}

	body := hn.auditPage(c, "user=bob&action=stop").Body.String()
	link := regexp.MustCompile(`<a href="([^"]+)"[^>]*id="act-audit-export"`).FindStringSubmatch(body)
	if link == nil || !strings.HasPrefix(link[1], auditCSVPath()+"?") || !strings.Contains(link[1], "user=bob") || !strings.Contains(link[1], "action=stop") {
		t.Errorf("export link %v does not carry the filters", link)
	}
}

// A cell a spreadsheet would read as a formula is sent as text (SPEC 14).
func TestAuditCSVEscapesFormulas(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	cells := []string{"=HYPERLINK(\"x\")", "+1", "-2+3", "@SUM(A1)", "\tx", "plain"}
	var entries []store.AuditEntry
	for _, d := range cells {
		entries = append(entries, store.AuditEntry{Username: "=cmd", Action: "console", Detail: d})
	}
	hn.addAudit(entries...)
	rows := hn.auditCSV(c, "")[1:]
	if len(rows) != len(cells) {
		t.Fatalf("%d rows, want %d", len(rows), len(cells))
	}
	for i, row := range rows {
		want := cells[len(cells)-1-i]
		if want != "plain" {
			want = "'" + want
		}
		if row[5] != want {
			t.Errorf("detail %q, want %q", row[5], want)
		}
		if row[1] != "'=cmd" {
			t.Errorf("user %q, want '=cmd", row[1])
		}
	}
}

var reAuditActionOption = regexp.MustCompile(`<option value="([^"]+)"[^>]*>([^<]+)</option>`)

// The action menu is in the order of its words, in the page's language,
// not of the recorded names (SPEC 12.9, 22).
func TestAuditActionMenuSortedByWords(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	hn.addAudit(
		store.AuditEntry{Action: "chat"}, store.AuditEntry{Action: "start"},
		store.AuditEntry{Action: "stop"}, store.AuditEntry{Action: "token-create"},
	)
	for _, tc := range []struct{ lang, want string }{
		{"en", "token-create chat start stop"},
		{"de", "token-create chat start stop"},
	} {
		rec := hn.get(auditLogPath(), withCookie(c), withCookie(&http.Cookie{Name: LangCookie, Value: tc.lang})) //nolint:gosec // a request cookie in a test
		menu := between(rec.Body.String(), `<select id="audit-action"`, "</select>")
		var got []string
		for _, m := range reAuditActionOption.FindAllStringSubmatch(menu, -1) {
			got = append(got, m[1])
		}
		if strings.Join(got, " ") != tc.want {
			t.Errorf("%s: menu %q, want %q", tc.lang, got, tc.want)
		}
	}
}

// closingWriter runs close at its nth write, to fail the store partway.
type closingWriter struct {
	*httptest.ResponseRecorder
	n     int
	close func()
}

func (w *closingWriter) Write(b []byte) (int, error) {
	w.n--
	if w.n == 0 {
		w.close()
	}
	return w.ResponseRecorder.Write(b)
}

// A read that fails after the first batch breaks the download, never a short
// file that looks whole (SPEC 12.9).
func TestAuditCSVFailurePartwayBreaksTheDownload(t *testing.T) {
	hn := newHarness(t, nil)
	alice := hn.addUser("alice", testPassword)
	var entries []store.AuditEntry
	for i := 0; i < auditCSVBatch+5; i++ {
		entries = append(entries, store.AuditEntry{Action: "start"})
	}
	hn.addAudit(entries...)
	s := exportServer(t, hn)
	// The second write is the first batch; the next read then fails.
	w := &closingWriter{ResponseRecorder: httptest.NewRecorder(), n: 2, close: func() { _ = hn.store.Close() }}
	defer func() {
		if v, _ := recover().(error); !errors.Is(v, http.ErrAbortHandler) {
			t.Errorf("recovered %v, want http.ErrAbortHandler", v)
		}
	}()
	s.handleAuditCSV(w, httptest.NewRequest(http.MethodGet, auditCSVPath(), nil), alice)
	t.Error("a failure partway did not abort the download")
}
