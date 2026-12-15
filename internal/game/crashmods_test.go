package game

import (
	"archive/zip"
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/game/crashreasons"
	"github.com/toddawhittaker/foreman/internal/notify"
	"github.com/toddawhittaker/foreman/internal/world"
)

// putTitledMod puts a mod zip name_1.0.0.zip, titled title when it is not
// "", in the world's mods folder.
func (r *rig) putTitledMod(id, name, title string) {
	r.t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, err := zw.Create(name + "_1.0.0/info.json")
	if err != nil {
		r.t.Fatal(err)
	}
	if _, err := f.Write([]byte(`{"name":"` + name + `","version":"1.0.0","title":"` + title + `","factorio_version":"2.0"}`)); err != nil {
		r.t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		r.t.Fatal(err)
	}
	r.writeFile(id, filepath.Join(world.ModsDir, name+"_1.0.0.zip"), buf.Bytes())
}

// SPEC 8.7, 8.10, 14.6: a crash's notification names the mods the game's
// log gives, by title, only when they are the world's installed mods, as
// the pages do (WorldCrashMods).
func TestCrashEventNamesOnlyTheWorldsMods(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	r.c.crashSettle = 5 * time.Second
	n := &recNotifier{}
	r.c.SetNotifier(n)
	r.stop = r.run(r.c)
	id := r.newWorld("Clash")
	r.start(id)
	waitEvents(t, n, notify.Start)
	r.putTitledMod(id, "fmexcl", "Exclusive")
	r.putTitledMod(id, "fmneeder", "")
	d := r.game.Daemon()
	for _, l := range []string{`   9.000 Error Util.cpp:81: Failed to load mod "fmexcl": `, "• fmexcl", "    • Incompatible with fmneeder"} {
		d.EmitLog(ContainerName(id), docker.Stdout, l)
	}
	if err := r.game.Crash(ContainerName(id), 1, false); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return n.count(notify.Crash) == 1 }, "the crash sent")
	if m := n.all()[1]; m.Reason != crashreasons.ModConflict || m.Mod != "Exclusive" || m.OtherMod != "fmneeder" || m.OtherUnnamed {
		t.Errorf("crash %+v, want both mods by title", m)
	}

	for _, tc := range []struct {
		mod, other, version string
		wantMod, wantOther  string
		unnamed             bool
	}{
		{"fmexcl", "fmneeder", "", "Exclusive", "fmneeder", false},
		// The second mod the world lacks is "another mod".
		{"fmexcl", "elsewhere", "", "Exclusive", "", true},
		{"elsewhere", "fmneeder", "", "", "", false},
		{"fmexcl", "fmexcl", "", "Exclusive", "", true},
		{"fmexcl", "base", "", "Exclusive", "base", false},
		// A built-in mod is never the world's mod at fault.
		{"base", "", "", "", "", false},
		// A control-stage error names the mod by title and version.
		{"Exclusive", "", "1.0.0", "Exclusive", "", false},
		{"Exclusive", "", "2.0.0", "", "", false},
	} {
		m := r.c.withWorldMods(notify.Message{World: notify.World{ID: id}, Mod: tc.mod, OtherMod: tc.other, ModVersion: tc.version})
		if m.Mod != tc.wantMod || m.OtherMod != tc.wantOther || m.OtherUnnamed != tc.unnamed || m.ModVersion != "" {
			t.Errorf("%s, %s: got %+v", tc.mod, tc.other, m)
		}
	}
	if m := r.c.withWorldMods(notify.Message{World: notify.World{ID: "gone"}, Mod: "fmexcl"}); m.Mod != "" || m.OtherMod != "" {
		t.Errorf("a world that is gone: %+v", m)
	}
}

// SPEC 8.10: a control-stage crash's notification names the mod its error
// gives by title and version.
func TestCrashEventMatchesAControlStageTitle(t *testing.T) {
	r := newRig(t, rigOptions{noRun: true})
	r.c.crashSettle = 5 * time.Second
	n := &recNotifier{}
	r.c.SetNotifier(n)
	r.stop = r.run(r.c)
	id := r.newWorld("Control")
	r.start(id)
	waitEvents(t, n, notify.Start)
	r.putTitledMod(id, "fmctl", "Control Mod")
	r.game.Daemon().EmitLog(ContainerName(id), docker.Stdout,
		`   9.000 Error ServerMultiplayerManager.cpp:85: MultiplayerManager failed: "The mod Control Mod (1.0.0) caused a non-recoverable error."`)
	if err := r.game.Crash(ContainerName(id), 1, false); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return n.count(notify.Crash) == 1 }, "the crash sent")
	if m := n.all()[1]; m.Reason != crashreasons.ModError || m.Mod != "Control Mod" {
		t.Errorf("crash %+v, want the mod by title", m)
	}
}
