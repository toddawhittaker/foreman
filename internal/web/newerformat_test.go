package web

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/auth"
	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/world"
)

// newerOnDisk marks world.json as written by a newer Foreman. WriteMeta
// refuses that, so the file is edited as text.
func newerOnDisk(t *testing.T, worlds *world.Manager, id string) {
	t.Helper()
	p := filepath.Join(worlds.Dirs().Worlds, id, world.MetaFile)
	b, err := os.ReadFile(p) //nolint:gosec // a test temp folder
	if err != nil {
		t.Fatal(err)
	}
	s := strings.Replace(string(b), `"format_version": 1`, `"format_version": 2`, 1)
	if s == string(b) {
		t.Fatalf("no format_version in %s", b)
	}
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil { //nolint:gosec // a test temp folder
		t.Fatal(err)
	}
}

// SPEC 5.1: an active world a newer Foreman wrote is not started by the
// Server page's Start or Restart, nor by start_server. No container is
// made, no mod list is written, and the page says why in the newer-format
// words.
func TestNewerFormatActiveWorldIsNotStarted(t *testing.T) {
	g, cs := mcpRig(t, auth.ScopeAdmin, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	newerOnDisk(t, g.worlds, id)
	modList := filepath.Join(g.worlds.Dirs().Worlds, id, world.ModsDir, world.ModListFile)

	g.wantRedirectHome(g.post(gamePath(id, "start"), url.Values{}))
	if err := g.waitResult(id, game.AuditStart); !errors.Is(err, world.ErrNewerFormat) {
		t.Errorf("Start: %v, want the newer-format refusal", err)
	}
	g.waitPage("A newer version of Foreman wrote this world")
	g.wantRedirectHome(g.post(gamePath(id, "restart"), url.Values{"countdown": {"0"}}))
	if err := g.waitResult(id, game.AuditRestart); !errors.Is(err, world.ErrNewerFormat) {
		t.Errorf("Restart: %v, want the newer-format refusal", err)
	}
	res, out := call(t, cs, "start_server", map[string]any{"world_id": id})
	mcpDidNotStart(t, "start_server", res, out)
	if got := resultText(res) + asJSON(out); !strings.Contains(got, "newer version of Foreman") {
		t.Errorf("start_server said %s, want the newer-format words", got)
	}
	if n := g.creates(); n != 0 {
		t.Errorf("%d containers created for a newer Foreman's world", n)
	}
	if _, err := os.Stat(modList); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("mod-list.json was written (stat: %v)", err)
	}
}
