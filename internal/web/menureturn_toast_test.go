package web

import (
	"context"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/world"
)

// The account menu's theme and language forms go back to the page, but
// never with the result parameters its toasts came from, so switching the
// theme or the language never shows a toast again (DESIGN 6, "Toasts";
// decision 2026-11-29). Every other parameter stays.
func TestMenuReturnDropsToastResults(t *testing.T) {
	r := newTestRenderer(t)
	msg := i18n.M("general.done")
	restored := []Toast{{Text: msg, Drop: dropRestored}}
	cases := []struct {
		name string
		page Page
	}{
		{"worlds unarchived", WorldsPage{Unarchived: &world.Summary{ID: "w1", Name: "Alpha"}}},
		{"worlds deleted", WorldsPage{Deleted: "Alpha"}},
		{"favorites renamed", FavoritesPage{Renamed: msg}},
		{"saves uploaded", SavesPage{Uploaded: "a.zip", Chosen: true}},
		{"snapshots done", SnapshotsPage{Done: msg, DoneParam: "taken", Removed: 2}},
		{"all snapshots", AllSnapshotsPage{Removed: 2, Restored: restored}},
		{"world done", WorldPage{Done: msg, UpdateDone: msg, Restored: restored}},
		{"general", GeneralPage{Saved: true}},
		{"schedule", SchedulePage{Saved: true}},
		{"notifications", NotificationsPage{Done: msg}},
		{"public mods", PublicModsSettingsPage{Done: "on"}},
		{"api tokens", APITokensPage{Done: "mcp-off"}},
		{"users", UsersPage{Done: "deleted"}},
		{"account", AccountPage{Done: msg}},
		{"mods restored", ModsPage{Restored: restored}},
		{"mod plan generated", ModPlanPage{Generated: true}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var drop []string
			for _, ts := range (view{Page: c.page}).Toasts() {
				drop = append(drop, ts.Drop...)
			}
			if len(drop) == 0 {
				t.Fatal("the case's toasts drop no parameter")
			}
			q := url.Values{"keep": {"1"}}
			for _, n := range drop {
				q.Set(n, "x")
			}
			req := httptest.NewRequest(http.MethodGet, "/some/page?"+q.Encode(), nil)
			req = req.WithContext(context.WithValue(req.Context(), localeKey{}, i18n.English))
			rec := httptest.NewRecorder()
			if err := r.Render(rec, req, 200, "todd", LiveState{}, nil, "", c.page); err != nil {
				t.Fatalf("Render: %v", err)
			}
			fields := menuReturnField.FindAllStringSubmatch(rec.Body.String(), -1)
			if len(fields) == 0 {
				t.Fatal("no return field")
			}
			for _, m := range fields {
				got, err := url.Parse(html.UnescapeString(m[1]))
				if err != nil {
					t.Fatal(err)
				}
				if got.Path != "/some/page" || got.Query().Get("keep") != "1" {
					t.Errorf("return %q, want /some/page with keep=1", m[1])
				}
				for _, n := range drop {
					if got.Query().Has(n) {
						t.Errorf("return %q still holds %q", m[1], n)
					}
				}
			}
		})
	}
}

// A page without toast results keeps its whole address.
func TestMenuReturnKeepsAddressWithoutToasts(t *testing.T) {
	if got := withoutToastResults("/a?done=1&b=2#x", nil); got != "/a?done=1&b=2#x" {
		t.Errorf("got %q", got)
	}
	if got := withoutToastResults("/a?done=1", []Toast{{Drop: []string{"done"}}}); got != "/a" {
		t.Errorf("got %q, want /a", got)
	}
	if got := withoutToastResults("", []Toast{{Drop: []string{"done"}}}); got != "" {
		t.Errorf("got %q, want empty", got)
	}
	// The banner's Renew toast, which any page can show, drops its own.
	v := view{Renewed: "ci"}
	if got := withoutToastResults("/a?done=renewed&name=ci&k=1", v.Toasts()); got != "/a?k=1" {
		t.Errorf("got %q, want /a?k=1", got)
	}
}
