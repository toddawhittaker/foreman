package world

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// SPEC 9.16, 14.18: only a zip whose info.json names it, and whose file
// name is <name>_<version>.zip for that name and version, is offered. An
// unrelated archive or a file that is not a zip at all is neither listed
// nor served, whatever its name.
func TestModShareOffersOnlyZipsIdentifiedAsMods(t *testing.T) {
	m, id, dir := sharedWorld(t, "alpha_1.0.0.zip")
	mods := filepath.Join(dir, ModsDir)
	// An archive with no info.json, such as diagnostics left in the folder.
	putModZip(t, dir, "diagnostics.zip", "logs", `not json`)
	// Raw bytes under a canonical-looking name.
	writeFile(t, filepath.Join(mods, "beta_1.0.0.zip"), "not a zip at all")
	// A real mod zip under another mod's name.
	putModZip(t, dir, "gamma_1.0.0.zip", "delta_1.0.0", `{"name":"delta","version":"1.0.0"}`)
	// A mod zip whose file name gives another version.
	putModZip(t, dir, "eps_2.0.0.zip", "eps_1.0.0", `{"name":"eps","version":"1.0.0"}`)
	// An info.json whose version Foreman cannot name a file with.
	putModZip(t, dir, "zeta_1.zip", "zeta_1", `{"name":"zeta","version":"1"}`)

	share, err := m.ModShare(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := shareFiles(share), []string{"alpha_1.0.0.zip"}; !slices.Equal(got, want) {
		t.Errorf("offered %v, want %v", got, want)
	}
	for _, file := range []string{"diagnostics.zip", "beta_1.0.0.zip", "gamma_1.0.0.zip", "eps_2.0.0.zip", "zeta_1.zip"} {
		if _, _, err := share.Open(file); !errors.Is(err, ErrModFileNotFound) {
			t.Errorf("Open(%q) = %v, want not found", file, err)
		}
	}
	// The signed-in Mods tab still lists them, to diagnose a broken install.
	all, err := m.Mods(id)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(all, func(mod InstalledMod) bool { return mod.File == "diagnostics.zip" }) {
		t.Error("the Mods tab no longer lists an unreadable zip")
	}
}

// The check binds to the file it read: a listed zip replaced with other
// bytes after the list was made is not served.
func TestModShareOpenRefusesAZipChangedAfterTheList(t *testing.T) {
	m, id, dir := sharedWorld(t, "alpha_1.0.0.zip")
	share, err := m.ModShare(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, ModsDir, "alpha_1.0.0.zip")
	tmp := p + ".new"
	writeFile(t, tmp, "not a zip at all, and longer than before so the size differs")
	if err := os.Rename(tmp, p); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(p, later, later); err != nil {
		t.Fatal(err)
	}
	if _, _, err := share.Open("alpha_1.0.0.zip"); !errors.Is(err, ErrModFileNotFound) {
		t.Errorf("Open of a replaced zip = %v, want not found", err)
	}
}
