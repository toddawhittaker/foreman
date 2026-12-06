package world

import (
	"path/filepath"
	"testing"
)

// droppedChange is a mod change on a stopped world whose plan the admin
// confirmed drops the named mods, as the game layer records it.
func droppedChange(t *testing.T, m *Manager, id string, change ModChange, drops ...string) Snapshot {
	t.Helper()
	unlock, err := m.Lock(id)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	s, err := m.ModSnapshotHeld(id, "alice", false)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.ApplyModsHeld(id, s, change, fingerprint(t, m, id)); err != nil {
		t.Fatal(err)
	}
	m.ContinueModRunHeld(id, s, drops)
	return s
}

// dropCheckWorld is a stopped 2.1 Space Age world whose save uses the mod
// foreman-test, installed and on.
func dropCheckWorld(t *testing.T) (*Manager, string) {
	t.Helper()
	m, id, dir := checkWorld(t, "2.1.24", true)
	putFixture(t, dir, "2.1.24-space-age-testmod.zip", "a.zip", t0)
	putModFor(t, dir, "foreman-test", "0.1.0", "2.1")
	putModList(t, dir, "base", "elevated-rails", "quality", "recycler", "space-age", "foreman-test")
	wantKinds(t, runCheck(t, m, id))
	return m, id
}

var offTestMod = ModChange{Enabled: map[string]bool{"foreman-test": false}}

// SPEC 7.4, 9.4: a drop confirmed on a stopped world is recorded for that
// world; the next start's check honours it, and the launch clears it.
func TestConfirmedDropIsHonouredByTheNextStartThenCleared(t *testing.T) {
	m, id := dropCheckWorld(t)
	droppedChange(t, m, id, offTestMod, "foreman-test")
	p := runCheck(t, m, id)
	wantKinds(t, p)
	if !p.OK() {
		t.Fatalf("the confirmed drop was not honoured: %+v", p)
	}
	if _, err := m.PrepareLoad(id); err != nil {
		t.Fatal(err)
	}
	wantKinds(t, runCheck(t, m, id), ProblemModDisabled)
}

// A confirmation names mods; a problem naming another mod still refuses.
func TestUnconfirmedDropStillRefuses(t *testing.T) {
	m, id := dropCheckWorld(t)
	droppedChange(t, m, id, offTestMod)
	wantKinds(t, runCheck(t, m, id), ProblemModDisabled)
	droppedChange(t, m, id, settingsChange("x"), "another-mod")
	wantKinds(t, runCheck(t, m, id), ProblemModDisabled)
}

// A later change in the same run keeps the earlier confirmation, since the
// game has not launched since.
func TestALaterChangeKeepsTheConfirmation(t *testing.T) {
	m, id := dropCheckWorld(t)
	droppedChange(t, m, id, offTestMod, "foreman-test")
	droppedChange(t, m, id, settingsChange("later"))
	wantKinds(t, runCheck(t, m, id))
}

// A change to the world outside a mod change ends the run, and with it the
// confirmation: the admin confirmed a world that is no longer there.
func TestAnOtherChangeDropsTheConfirmation(t *testing.T) {
	m, id := dropCheckWorld(t)
	dir := filepath.Join(m.Dirs().Worlds, id)
	droppedChange(t, m, id, offTestMod, "foreman-test")
	putFixture(t, dir, "2.1.24-space-age-testmod.zip", "b.zip", t0.Add(1))
	wantKinds(t, runCheck(t, m, id), ProblemModDisabled)
}

// A ban, unban or admin change while the game is stopped writes a player
// list, which is not a change to the world's mods: the confirmation holds.
// The run still ends, as its snapshot would undo the list change (SPEC 9.4).
func TestAPlayerListChangeKeepsTheConfirmation(t *testing.T) {
	for _, file := range []string{ServerBanListFile, ServerAdminListFile, ServerWhiteListFile} {
		t.Run(file, func(t *testing.T) {
			m, id := dropCheckWorld(t)
			dir := filepath.Join(m.Dirs().Worlds, id)
			droppedChange(t, m, id, offTestMod, "foreman-test")
			writeAt(t, filepath.Join(dir, ConfigDir, file), `["bob"]`, t0.Add(1))
			wantKinds(t, runCheck(t, m, id))
			if _, ok := m.ModRunSnapshot(id); ok {
				t.Error("the run's snapshot still undoes mod changes after a list change")
			}
		})
	}
}

// SPEC 7.4: a drop that is not a mod problem, a save using Space Age on a
// world with it off, is confirmed the same way, by every Space Age mod the
// problem names.
func TestConfirmedSpaceAgeDropIsHonoured(t *testing.T) {
	m, id, dir := checkWorld(t, "2.0.77", false)
	putFixture(t, dir, "2.0.77-space-age.zip", "a.zip", t0)
	putModList(t, dir, "base")
	wantKinds(t, runCheck(t, m, id), ProblemSpaceAgeOff)
	droppedChange(t, m, id, settingsChange("x"), "space-age")
	wantKinds(t, runCheck(t, m, id), ProblemSpaceAgeOff)
	droppedChange(t, m, id, settingsChange("y"), "elevated-rails", "quality", "space-age")
	wantKinds(t, runCheck(t, m, id))
}

// One problem naming two mods passes only when both are confirmed; a Space
// Age problem passes by the Space Age mods it names (SPEC 7.4).
func TestConfirmedDropNeedsEveryNamedMod(t *testing.T) {
	two := Problem{Kind: ProblemModDisabled, Mods: []string{"a", "b"}}
	cases := []struct {
		p     Problem
		drops []string
		want  bool
	}{
		{two, []string{"a", "b"}, true},
		{two, []string{"a"}, false},
		{two, nil, false},
		{Problem{Kind: ProblemModMissing, Mods: []string{"a"}}, []string{"a"}, true},
		{Problem{Kind: ProblemSpaceAgeOff, Names: []string{"space-age"}}, []string{"space-age"}, true},
		{Problem{Kind: ProblemSpaceAgeOff, Names: []string{"quality", "space-age"}}, []string{"space-age"}, false},
		{Problem{Kind: ProblemModDisabled}, []string{"a"}, false},
		{Problem{Kind: ProblemSaveNewer, Mods: []string{"a"}}, []string{"a"}, false},
	}
	for _, c := range cases {
		if got := DropConfirmed(c.p, c.drops); got != c.want {
			t.Errorf("DropConfirmed(%+v, %v) = %v, want %v", c.p, c.drops, got, c.want)
		}
	}
}
