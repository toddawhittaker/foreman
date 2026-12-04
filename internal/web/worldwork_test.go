package web

import "testing"

// SPEC 5.10, 7.2, 9.13: one rule says whether anything runs on a world, so
// the world's page, its Mods tab and the delete check never disagree: an
// operation of server control, or an action of the web layer that holds no
// operation yet or none at all, such as an import.
func TestOneRuleForWhatRunsOnAWorld(t *testing.T) {
	hn := newHarness(t, nil)
	s := hn.h.(*Handler).srv
	_, id := hn.seedTwo()
	sum, err := hn.worlds.Get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	check := func(what string, want bool) {
		t.Helper()
		mods, err := s.modsPage(t.Context(), sum)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{
			"world page":   s.worldWork(id).working(),
			"mods tab":     mods.Working,
			"delete check": !s.deleteBusy(id, s.worldName).IsZero(),
		}
		for where, runs := range got {
			if runs != want {
				t.Errorf("%s: the %s says something runs: %v, want %v", what, where, runs, want)
			}
		}
	}
	check("nothing runs", false)

	s.runs.mu.Lock()
	s.runs.running[id]++
	s.runs.mu.Unlock()
	check("a web action runs", true)

	s.runs.mu.Lock()
	delete(s.runs.running, id)
	s.runs.mu.Unlock()
	check("the action ended", false)
}
