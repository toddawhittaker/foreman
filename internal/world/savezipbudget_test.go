package world

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/toddawhittaker/foreman/internal/savefile"
)

// SPEC 14.6: the inbox preview reads the newest save with the same zip
// directory limits as an upload, so an over-budget save is left unread
// rather than built in memory.
func TestInboxPreviewSkipsAnOverBudgetSave(t *testing.T) {
	m, _ := newTestManager(t)
	write(t, filepath.Join(m.dirs.Imports, "huge", "a.zip"), string(overBudgetSave(t)), t0)
	f, err := m.InboxEntry("huge")
	if err != nil {
		t.Fatal(err)
	}
	if f.Read || f.GameVersion != "" {
		t.Errorf("over-budget save was read: %+v", f)
	}
}

// SPEC 14.6: the pre-start check and sync from save refuse an over-budget
// save as unreadable.
func TestPreStartRefusesAnOverBudgetSave(t *testing.T) {
	m, id, dir := checkWorld(t, "2.0.77", false)
	write(t, filepath.Join(dir, SavesDir, "a.zip"), string(overBudgetSave(t)), t0)
	putModList(t, dir, "base")
	if _, err := m.SaveMods(id, "a.zip"); !errors.Is(err, savefile.ErrZipTooBig) {
		t.Errorf("SaveMods: %v, want ErrZipTooBig", err)
	}
	p := runCheck(t, m, id)
	wantKinds(t, p, ProblemSaveUnreadable)
}
