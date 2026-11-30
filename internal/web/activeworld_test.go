package web

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// SPEC 7: an active world whose folder is gone is no active world, so the
// Server page shows its empty state rather than an error.
func TestServerPageActiveWorldFolderGone(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	if err := os.RemoveAll(filepath.Join(g.worlds.Dirs().Worlds, id)); err != nil {
		t.Fatal(err)
	}
	rep := g.harness.get(PathServer, withCookie(g.cookie))
	if rep.Code != http.StatusOK || !strings.Contains(rep.Body.String(), "No active world") {
		t.Errorf("Server page with the active folder gone: %d\n%s", rep.Code, rep.Body.String())
	}
}

// SPEC 7: an active id that names a file, not a folder, is no active world.
func TestServerPageActiveWorldIsNotAFolder(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	dir := filepath.Join(g.worlds.Dirs().Worlds, id)
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("not a world"), 0o600); err != nil {
		t.Fatal(err)
	}
	rep := g.harness.get(PathServer, withCookie(g.cookie))
	if rep.Code != http.StatusOK || !strings.Contains(rep.Body.String(), "No active world") {
		t.Errorf("Server page with the active id a file: %d\n%s", rep.Code, rep.Body.String())
	}
}

// SPEC 7, 16: finding the active world reads that world alone, so another
// world's unreadable folder does not turn the Server page into an error.
func TestServerPageIgnoresAnUnreadableOtherWorld(t *testing.T) {
	g := newGameRig(t, image21)
	g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	other, err := g.worlds.Create(context.Background(), "Other", "2.1.24", false)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(g.worlds.Dirs().Worlds, other)
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o750) }) //nolint:gosec // a test temp folder
	if _, err := g.worlds.List(context.Background()); err == nil {
		t.Skip("an unreadable folder still lists here (running as root?)")
	}
	rep := g.harness.get(PathServer, withCookie(g.cookie))
	if rep.Code != http.StatusOK || !strings.Contains(rep.Body.String(), "Base") || strings.Contains(rep.Body.String(), "No active world") {
		t.Errorf("Server page with another world unreadable: %d\n%s", rep.Code, rep.Body.String())
	}
}
