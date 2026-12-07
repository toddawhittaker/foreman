package modportal

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"
)

func TestLookup(t *testing.T) {
	p, c, _ := fakePortal(t)
	ctx := context.Background()
	p.AddZipFor("2.1", "only-new", "1.0.0")

	// In the list: found by exact name in any case, with no /full call.
	h, err := c.Lookup(ctx, "2.0", "krastorio2")
	if err != nil || h.Name != "Krastorio2" || h.LatestVersion == "" {
		t.Fatalf("list hit: %+v, %v", h, err)
	}
	// A longer name that only starts the same is not the mod.
	if _, err := c.Lookup(ctx, "2.0", "krastorio"); !errors.Is(err, ErrNotOnPortal) {
		t.Errorf("prefix of a name: got %v, want ErrNotOnPortal", err)
	}
	if p.FullCalls("Krastorio2") != 0 {
		t.Error("a mod in the list needed a /full call")
	}
	// Not in the list but on the portal with a release for the line.
	h, err = c.Lookup(ctx, "2.0", "chest-auto-sort")
	if err != nil || h.Name != "chest-auto-sort" || h.FactorioVersion != "2.0" || h.LatestVersion == "" {
		t.Errorf("full hit: %+v, %v", h, err)
	}
	// The hit built from /full carries the date of the release it names.
	if want := time.Date(2024, 10, 24, 21, 2, 35, 152000000, time.UTC); !h.ReleasedAt.Equal(want) {
		t.Errorf("full hit ReleasedAt %v, want %v", h.ReleasedAt, want)
	}
	// On the portal, but with no release for the line.
	if _, err := c.Lookup(ctx, "2.0", "only-new"); !errors.Is(err, ErrNoRelease) {
		t.Errorf("no release for the line: got %v, want ErrNoRelease", err)
	}
	// Not on the portal at all.
	if _, err := c.Lookup(ctx, "2.0", "no-such-mod"); !errors.Is(err, ErrNotOnPortal) {
		t.Errorf("unknown: got %v, want ErrNotOnPortal", err)
	}
}

// A mod found only through its /full reply is named by its newest release
// on the line, whatever order the portal sends: past a release on another
// line, and the later of two releases of one version.
func TestLookupNamesTheNewestReleaseOnTheLine(t *testing.T) {
	rel := func(v, line, date string) string {
		return `{"version":"` + v + `","file_name":"m_` + v + `.zip","download_url":"/download/m/` + date + `",` +
			`"released_at":"` + date + `T00:00:00Z","info_json":{"factorio_version":"` + line + `"}}`
	}
	tests := []struct {
		name, releases, version, date string
	}{
		{"sorted", rel("1.0.0", "2.0", "2024-01-01") + "," + rel("1.1.0", "2.0", "2024-02-01"), "1.1.0", "2024-02-01"},
		{"portal order reversed", rel("1.1.0", "2.0", "2024-02-01") + "," + rel("1.0.0", "2.0", "2024-01-01"), "1.1.0", "2024-02-01"},
		{"another line in between", rel("1.0.0", "2.0", "2024-01-01") + "," + rel("1.1.0", "2.1", "2024-02-01") + "," +
			rel("1.2.0", "2.0", "2024-03-01"), "1.2.0", "2024-03-01"},
		{"newest on another line", rel("1.0.0", "2.0", "2024-01-01") + "," + rel("1.2.0", "2.1", "2024-03-01"), "1.0.0", "2024-01-01"},
		{"two releases of one version", rel("1.0.0", "2.0", "2024-01-01") + "," + rel("1.0.0", "2.0", "2024-01-02"), "1.0.0", "2024-01-02"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := handlerClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/mods" {
					_, _ = w.Write([]byte(`{"pagination":null,"results":[]}`))
					return
				}
				_, _ = w.Write([]byte(`{"name":"m","title":"M","releases":[` + tc.releases + `]}`))
			})
			h, err := c.Lookup(context.Background(), "2.0", "m")
			if err != nil {
				t.Fatal(err)
			}
			if h.LatestVersion != tc.version || h.ReleasedAt.Format("2006-01-02") != tc.date {
				t.Errorf("hit %s from %v, want %s from %s", h.LatestVersion, h.ReleasedAt, tc.version, tc.date)
			}
		})
	}
}
