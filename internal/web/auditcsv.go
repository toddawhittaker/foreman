package web

import (
	"encoding/csv"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/store"
)

func auditCSVPath() string { return auditLogPath() + ".csv" }

// auditCSVBatch is how many entries one read of the log takes while the
// export streams, so a long log is never held in memory.
const auditCSVBatch = 500

// auditExportPath is the export's address for the filters in force; the
// page size and the cursors do not apply to an export.
func auditExportPath(f store.AuditFilter) string {
	q := url.Values{}
	for k, v := range map[string]string{"user": f.Username, "action": f.Action, "world": f.WorldID} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if len(q) == 0 {
		return auditCSVPath()
	}
	return auditCSVPath() + "?" + q.Encode()
}

// csvCell keeps a spreadsheet from reading a cell as a formula: a detail or
// a name the log holds can start with any character (SPEC 12.9, 14).
func csvCell(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}

// handleAuditCSV sends every entry the filters match, newest first, with the
// same columns and words as the page (SPEC 12.9).
func (s *server) handleAuditCSV(w http.ResponseWriter, r *http.Request, _ store.User) {
	ctx := r.Context()
	loc := localeOf(r)
	q := r.URL.Query()
	f := store.AuditFilter{Username: q.Get("user"), Action: q.Get("action"), WorldID: q.Get("world"), Limit: auditCSVBatch}
	entries, err := s.store.ListAudit(ctx, f)
	if err != nil {
		s.fail(w, r, "list the audit log", err)
		return
	}
	worlds, err := s.worlds.List(ctx)
	if err != nil {
		s.fail(w, r, "list the worlds for the audit log", err)
		return
	}
	names := make(map[string]string, len(worlds))
	for _, sum := range worlds {
		names[sum.ID] = sum.Name
	}

	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Disposition", attachment("foreman-audit-log.csv"))
	// The byte order mark tells a spreadsheet the file is UTF-8, so names in
	// any of the eight languages read right.
	if _, err := w.Write([]byte("\ufeff")); err != nil {
		return
	}
	out := csv.NewWriter(w)
	_ = out.Write([]string{
		loc.T("audit.fact.time"), loc.T("audit.fact.user"), loc.T("audit.fact.token"),
		loc.T("audit.filter.action"), loc.T("audit.fact.world"), loc.T("audit.fact.detail"),
	})
	for len(entries) > 0 {
		for _, e := range entries {
			_ = out.Write(auditCSVRow(loc, e, names))
		}
		out.Flush()
		if out.Error() != nil || len(entries) < auditCSVBatch {
			return
		}
		f.Before = auditCursorOf(entries[len(entries)-1])
		if entries, err = s.store.ListAudit(ctx, f); err != nil {
			// The headers are gone, so only a broken connection tells the
			// browser the file is cut short.
			s.log.Warn("list the audit log for the export", "error", err)
			panic(http.ErrAbortHandler)
		}
	}
}

func auditCSVRow(loc i18n.Locale, e store.AuditEntry, names map[string]string) []string {
	action := e.Action
	if word, ok := auditActionWords[e.Action]; ok {
		action = loc.Format(word)
	}
	world := ""
	if e.WorldID != "" {
		if name, ok := names[e.WorldID]; ok {
			world = name
		} else {
			world = loc.Format(i18n.M("audit.world.deleted", "world", e.WorldID))
		}
	}
	cells := []string{e.Time.UTC().Format(time.RFC3339), e.Username, e.TokenName, action, world, e.Detail}
	for i, c := range cells {
		cells[i] = csvCell(c)
	}
	return cells
}
