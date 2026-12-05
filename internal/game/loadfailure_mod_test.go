package game

import (
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/game/crashreasons"
	"github.com/toddawhittaker/foreman/internal/secret"
)

// SPEC 8.7, 8.9: a mod's error names the mod as the game's own error line
// does: by name in a data-stage error, by title in a control-stage one.
func TestLoadReasonNamesTheFailedMod(t *testing.T) {
	for _, tc := range []struct{ fixture, want string }{
		{"1.1.110/run-mod-lua-error.log", "brokenlua"},
		{"2.0.77/run-mod-lua-error.log", "brokenlua"},
		{"2.1.24/run-mod-lua-error.log", "brokenlua"},
		{"2.1.24/run-mod-runtime-error.log", "Even Distribution"},
		{"2.1.24/run-mod-runtime-error-ingame.log", "Even Distribution"},
		{"2.1.24/run-mod-real-on-init-error.log", "Even Distribution"},
	} {
		f := readAll(capturedRun(t, tc.fixture))
		r, _, _ := f.crashReason(masking())
		if r.Kind != crashreasons.ModError || r.Mod != tc.want {
			t.Errorf("%s: kind %q mod %q, want %q %q", tc.fixture, r.Kind, r.Mod, crashreasons.ModError, tc.want)
		}
		if s := f.reason(masking()); s.Mod != tc.want {
			t.Errorf("%s: a start's reason names %q, want %q", tc.fixture, s.Mod, tc.want)
		}
	}
}

// A crash loop's newest run, still loading, names the mod of the run
// before it, as it does that run's kind (SPEC 8.9).
func TestCrashReasonNamesTheEarlierRunsMod(t *testing.T) {
	loading := "   0.5 Loading map /factorio/saves/a.zip: 10 bytes."
	fatal := `   1.2 Error ServerMultiplayerManager.cpp:85: MultiplayerManager failed: "The mod Even Distribution (2.1.0) caused a non-recoverable error.`
	failed := "   1.2 Info ServerMultiplayerManager.cpp:814: updateTick(4294967295) changing state from(CreatingGame) to(InitializationFailed)"
	inGame := "   0.6 Info ServerMultiplayerManager.cpp:814: updateTick(0) changing state from(CreatingGame) to(InGame)"
	f := readAll([]string{loading, fatal, failed, loading})
	r, _, _ := f.crashReason(masking())
	if r.Kind != crashreasons.ModError || r.Mod != "Even Distribution" {
		t.Errorf("a run still loading: got %+v", r)
	}
	// A newer run that reached the game said its own: no older mod is named.
	f = readAll([]string{loading, fatal, failed, loading, inGame})
	r, _, _ = f.crashReason(masking())
	if r.Mod != "" {
		t.Errorf("a run that reached the game still names %q", r.Mod)
	}
}

// Only a mod's error names a mod: a missing dependency, which outranks it,
// is worded without one.
func TestOnlyAModErrorNamesAMod(t *testing.T) {
	f := readAll(capturedRun(t, "2.1.24/run-mod-missing-dep.log"))
	r := f.reason(masking())
	if r.Mod != "" {
		t.Errorf("a missing dependency names mod %q", r.Mod)
	}
}

// SPEC 14.8: the name is the mod author's text from the log. It is masked
// like any log line, loses control and format characters, and is cut.
func TestFailedModNameIsUntrusted(t *testing.T) {
	pw := secret.New("hunter2-rcon")
	for _, tc := range []struct {
		name, title string
		ok          func(string) bool
	}{
		{"a secret", "Leaky hunter2-rcon", func(s string) bool { return !strings.Contains(s, "hunter2") && strings.Contains(s, Mask) }},
		{"control characters", "Bad\x1b[31m\tMod\u202e", func(s string) bool { return s == "Bad[31m Mod" }},
		{"a long title", strings.Repeat("n", 300), func(s string) bool { return s == strings.Repeat("n", maxShownModName)+"…" }},
	} {
		line := `   1.2 Error MainLoop.cpp:1505: Exception at tick 0: The mod ` + tc.title + ` (1.0.0) caused a non-recoverable error.`
		f := readAll([]string{line})
		got := f.reason(masking(pw)).Mod
		if !tc.ok(got) {
			t.Errorf("%s: shown as %q", tc.name, got)
		}
	}
	data := "   0.2 Error Util.cpp:81: Failed to load mod \"x\x07y\": __x__/data.lua:1: boom"
	f := readAll([]string{data})
	if got := f.reason(masking()).Mod; got != "xy" {
		t.Errorf("a data-stage name is shown as %q", got)
	}
}

// SPEC 14.8: a secret the author split with a format character, or one that
// straddles the old 4096-character cut, is still masked in what is shown.
func TestFailedModNameMasksBeforeItCuts(t *testing.T) {
	pw := secret.New("hunter2-rcon")
	for _, tc := range []struct{ name, title string }{
		{"split by a zero-width space", "Leaky hunter2\u200b-rcon"},
		{"split by a soft hyphen", "Leaky hun\u00adter2-rcon"},
		{"across the old cut", strings.Repeat(" ", 4090) + "hunter2-rcon"},
	} {
		data := "   0.2 Error Util.cpp:81: Failed to load mod \"" + tc.title + "\": __x__/data.lua:1: boom"
		f := readAll([]string{data})
		got := f.reason(masking(pw)).Mod
		if strings.Contains(got, "hunter") || strings.Contains(got, "rcon") || !strings.Contains(got, Mask) {
			t.Errorf("%s: shown as %q", tc.name, got)
		}
	}
}

// A name cannot draw over the text near it with a pile of combining marks:
// after two in a row, the rest are dropped.
func TestShownNameLimitsCombiningMarks(t *testing.T) {
	marks := strings.Repeat("́", 50)
	for _, tc := range []struct{ in, want string }{
		{"a" + marks + "b", "á́b"},
		{"áb́̂̃c", "áb́̂c"},
		{"é", "é"},
	} {
		if got := shownName(tc.in, masking()); got != tc.want {
			t.Errorf("shownName(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// In a crash loop whose runs fail on one mod and then another, the mod
// shown is the newest run's, always with that run's kind (SPEC 8.9).
func TestCrashLoopNamesTheNewestRunsMod(t *testing.T) {
	loading := "   0.5 Loading map /factorio/saves/a.zip: 10 bytes."
	failed := "   1.2 Info ServerMultiplayerManager.cpp:814: updateTick(4294967295) changing state from(CreatingGame) to(InitializationFailed)"
	alpha := `   1.2 Error ServerMultiplayerManager.cpp:85: MultiplayerManager failed: "The mod Alpha (1.0.0) caused a non-recoverable error.`
	beta := `   0.2 Error Util.cpp:81: Failed to load mod "beta": __beta__/data.lua:1: boom`
	f := readAll([]string{loading, alpha, failed, loading, beta, failed})
	r, _, _ := f.crashReason(masking())
	if r.Kind != crashreasons.ModError || r.Mod != "beta" || !strings.Contains(r.Said, "beta") || strings.Contains(r.Said, "Alpha") {
		t.Errorf("newest run failed on beta: got %+v", r)
	}
	// Newest run still loading: the run before it, beta, is named.
	f = readAll([]string{loading, alpha, failed, loading, beta, failed, loading})
	r, _, _ = f.crashReason(masking())
	if r.Kind != crashreasons.ModError || r.Mod != "beta" {
		t.Errorf("newest run still loading: got %+v", r)
	}
}
