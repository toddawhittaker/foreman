package game

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/game/crashreasons"
	"github.com/toddawhittaker/foreman/internal/notify"
	"github.com/toddawhittaker/foreman/internal/world"
)

// putMods puts mod files named name_1.0.0.zip in the world's mods folder.
func (r *rig) putMods(id string, names ...string) {
	r.t.Helper()
	dir := filepath.Join(r.worldDir(id), world.ModsDir)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		r.t.Fatal(err)
	}
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n+"_1.0.0.zip"), []byte("zip"), 0o600); err != nil {
			r.t.Fatal(err)
		}
	}
}

// SPEC 8.7, 8.10, 14.6: a crash's notification names the mods the game's
// log gives only when they are the world's own installed mods.
func TestCrashEventNamesOnlyTheWorldsMods(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	r.c.crashSettle = 5 * time.Second
	n := &recNotifier{}
	r.c.SetNotifier(n)
	r.stop = r.run(r.c)
	id := r.newWorld("Clash")
	r.start(id)
	waitEvents(t, n, notify.Start)
	r.putMods(id, "fmexcl", "fmneeder")
	d := r.game.Daemon()
	for _, l := range []string{`   9.000 Error Util.cpp:81: Failed to load mod "fmexcl": `, "• fmexcl", "    • Incompatible with fmneeder"} {
		d.EmitLog(ContainerName(id), docker.Stdout, l)
	}
	if err := r.game.Crash(ContainerName(id), 1, false); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return n.count(notify.Crash) == 1 }, "the crash sent")
	if m := n.all()[1]; m.Reason != crashreasons.ModConflict || m.Mod != "fmexcl" || m.OtherMod != "fmneeder" {
		t.Errorf("crash %+v, want both mods", m)
	}

	for _, tc := range []struct{ mod, other, wantMod, wantOther string }{
		{"fmexcl", "fmneeder", "fmexcl", "fmneeder"},
		{"fmexcl", "elsewhere", "fmexcl", ""},
		{"elsewhere", "fmneeder", "", ""},
		{"fmexcl", "fmexcl", "fmexcl", ""},
		// A built-in mod is never the world's mod at fault.
		{"base", "", "", ""},
	} {
		if m, o := r.c.worldModNames(id, tc.mod, tc.other); m != tc.wantMod || o != tc.wantOther {
			t.Errorf("%s, %s: got %q %q", tc.mod, tc.other, m, o)
		}
	}
	if m, o := r.c.worldModNames("gone", "fmexcl", ""); m != "" || o != "" {
		t.Errorf("a world that is gone: %q %q", m, o)
	}
}
