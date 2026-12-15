package game

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/game/crashreasons"
	"github.com/toddawhittaker/foreman/internal/secret"
)

// conflictSaid is the game's line for the captured clash: fmremover deletes
// a technology that fmneeder's other technology needs.
const conflictSaid = "Error in assignID: technology with name 'fmneeder-base' does not exist. It was removed by fmremover."

// SPEC 8.7: starting a server whose mods clash names the reason and the
// mods the game's lines give, on every line the clash exists.
func TestLoadReasonNamesConflictingMods(t *testing.T) {
	for _, tc := range []struct {
		fixture, mod, other, said string
	}{
		{"1.1.110/run-mod-conflict.log", "fmremover", "", conflictSaid},
		{"2.0.77/run-mod-conflict.log", "fmremover", "", conflictSaid},
		{"2.1.24/run-mod-conflict.log", "fmremover", "", conflictSaid},
		{"2.0.77/run-mod-incompatible.log", "fmexcl", "fmneeder", `Failed to load mod "fmexcl": Incompatible with fmneeder`},
		{"2.1.24/run-mod-incompatible.log", "fmexcl", "fmneeder", `Failed to load mod "fmexcl": Incompatible with fmneeder`},
	} {
		f := readAll(capturedRun(t, tc.fixture))
		r := f.reason(masking())
		if r.Kind != crashreasons.ModConflict || r.Mod != tc.mod || r.OtherMod != tc.other || r.Said != tc.said {
			t.Errorf("%s: got kind %q mod %q other %q said %q", tc.fixture, r.Kind, r.Mod, r.OtherMod, r.Said)
		}
		c, _, _ := f.crashReason(masking())
		if c.Kind != crashreasons.ModConflict || c.Mod != tc.mod || c.OtherMod != tc.other {
			t.Errorf("%s: a crash got %+v", tc.fixture, c)
		}
	}
}

// A crash loop's newest run, still loading, names the mods of the run
// before it (SPEC 8.9).
func TestCrashReasonNamesTheEarlierRunsConflict(t *testing.T) {
	run := capturedRun(t, "2.1.24/run-mod-incompatible.log")
	f := readAll(run, []string{"   0.5 Loading map /factorio/saves/a.zip: 10 bytes."})
	r, _, _ := f.crashReason(masking())
	if r.Kind != crashreasons.ModConflict || r.Mod != "fmexcl" || r.OtherMod != "fmneeder" {
		t.Errorf("got %+v", r)
	}
}

// A missing dependency's message has nothing after its first line, so
// Factorio's words are the reason under it (SPEC 8.7).
func TestLoadReasonSaysTheMissingDependency(t *testing.T) {
	f := readAll(capturedRun(t, "2.1.24/run-mod-missing-dep.log"))
	r := f.reason(masking())
	want := `Failed to load mod "needsdep": Missing required dependency nonexistent-mod >= 1.0.0`
	if r.Kind != crashreasons.ModMissingDependency || r.Said != want || r.Mod != "" {
		t.Errorf("got %+v, want said %q", r, want)
	}
}

// SPEC 5.6, 9.6, 8.7: a failed mod settings run gives the same reason a
// failed start does, from the real game's output of that run.
func TestRunFailureReasonFromRealModSettingsRuns(t *testing.T) {
	for _, tc := range []struct {
		fixture, kind, mod, other, said string
	}{
		{"1.1.110/modsettings-mod-conflict.log", crashreasons.ModConflict, "fmremover", "", conflictSaid},
		{"2.0.77/modsettings-mod-conflict.log", crashreasons.ModConflict, "fmremover", "", conflictSaid},
		{"2.1.24/modsettings-mod-conflict.log", crashreasons.ModConflict, "fmremover", "", conflictSaid},
		{"2.0.77/modsettings-mod-incompatible.log", crashreasons.ModConflict, "fmexcl", "fmneeder", `Failed to load mod "fmexcl": Incompatible with fmneeder`},
		{"2.1.24/modsettings-mod-incompatible.log", crashreasons.ModConflict, "fmexcl", "fmneeder", `Failed to load mod "fmexcl": Incompatible with fmneeder`},
		{"1.1.110/modsettings-mod-lua-error.log", crashreasons.ModError, "fmbrokenlua", "", `Failed to load mod "fmbrokenlua": __fmbrokenlua__/data.lua:1: deliberate failure for capture`},
		{"2.0.77/modsettings-mod-lua-error.log", crashreasons.ModError, "fmbrokenlua", "", `Failed to load mod "fmbrokenlua": __fmbrokenlua__/data.lua:1: deliberate failure for capture`},
		{"2.1.24/modsettings-mod-lua-error.log", crashreasons.ModError, "fmbrokenlua", "", `Failed to load mod "fmbrokenlua": __fmbrokenlua__/data.lua:1: deliberate failure for capture`},
	} {
		t.Run(tc.fixture, func(t *testing.T) {
			r, ok := RunFailureReason(crashRun(t, capturedRun(t, tc.fixture), 1))
			if !ok || r.Kind != tc.kind || r.Mod != tc.mod || r.OtherMod != tc.other || r.Said != tc.said {
				t.Errorf("got %+v ok %v, want kind %q mod %q other %q said %q", r, ok, tc.kind, tc.mod, tc.other, tc.said)
			}
		})
	}
}

// Every kind a start names, read from a failed one-off run (SPEC 8.7).
func TestRunFailureReasonKinds(t *testing.T) {
	for _, tc := range []struct {
		name               string
		log                []string
		kind, mod, saidHas string
	}{
		{"a mod's data-stage error", capturedRun(t, "2.1.24/run-mod-lua-error.log"), crashreasons.ModError, "brokenlua", `Failed to load mod "brokenlua"`},
		{"a missing dependency", capturedRun(t, "2.1.24/run-mod-missing-dep.log"), crashreasons.ModMissingDependency, "", "Missing required dependency nonexistent-mod"},
		{"a control-stage error", capturedRun(t, "2.1.24/run-mod-runtime-error.log"), crashreasons.ModError, "Even Distribution", "The mod Even Distribution (2.1.0) caused a non-recoverable error"},
		{"an unknown line", []string{"   0.5 Error Util.cpp:81: something new went wrong"}, "", "", "something new went wrong"},
		{"mods made for another version", []string{
			`   0.013 Error Util.cpp:81: Failed to load mods: `,
			"• oldmod",
			"    • Incompatible Factorio version (current: 2.1, required: 2.0)",
		}, crashreasons.ModsForOtherVersion, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, ok := RunFailureReason(crashRun(t, tc.log, 1))
			if !ok || r.Kind != tc.kind || r.Mod != tc.mod || !strings.Contains(r.Said, tc.saidHas) {
				t.Errorf("got %+v ok %v, want kind %q mod %q said with %q", r, ok, tc.kind, tc.mod, tc.saidHas)
			}
			if tc.kind == crashreasons.ModsForOtherVersion && (r.Mods != 1 || len(r.Shown) != 1 || r.Shown[0] != "oldmod" || r.Required != "2.0") {
				t.Errorf("mods for another version: got %+v", r)
			}
		})
	}
	// A run with no error line is still the game's failure, with nothing to say.
	if r, ok := RunFailureReason(crashRun(t, []string{"   0.1 Goodbye"}, 1)); !ok || !r.IsZero() {
		t.Errorf("a silent failure: got %+v ok %v", r, ok)
	}
}

// Out of memory keeps its own wording, and an error that is not the game's
// failure has no reason to read (SPEC 5.6, 8.7).
func TestRunFailureReasonOnlyForGameFailures(t *testing.T) {
	for _, err := range []error{
		&PreviewError{OOM: true, ErrorLine: `Error Util.cpp:81: Failed to load mod "a": __a__/data.lua:1: boom`},
		errors.New(`Error Util.cpp:81: Failed to load mod "a": __a__/data.lua:1: boom`),
		ErrPreviewTimeout,
		nil,
	} {
		if r, ok := RunFailureReason(err); ok || !r.IsZero() {
			t.Errorf("%v: got %+v ok %v", err, r, ok)
		}
	}
	// A wrapped failure, as the mod settings page keeps it, is still read.
	pe := &PreviewError{ExitCode: 1, ErrorLine: "Error Util.cpp:81: " + conflictSaid}
	if r, ok := RunFailureReason(modSettingsError(pe)); !ok || r.Mod != "fmremover" {
		t.Errorf("a wrapped failure: got %+v ok %v", r, ok)
	}
}

// SPEC 14.1, 14.6, 14.8: the game's words are untrusted. A secret is
// masked before the cut, the line is cut, and mod names lose control
// characters and are cut.
func TestRunFailureReasonIsUntrusted(t *testing.T) {
	pw := secret.New("hunter2-rcon")
	long := strings.Repeat("x", 290) + "hunter2-rcon tail " + strings.Repeat("y", 400)
	pe := &PreviewError{ExitCode: 1, ErrorLine: "Error Util.cpp:81: " + long}
	r, ok := RunFailureReason(pe, pw)
	if !ok || strings.Contains(r.Said, "hunter2") || strings.Contains(r.Said, "hunter") || len([]rune(r.Said)) > maxErrorLine {
		t.Errorf("said %q", r.Said)
	}
	pe = &PreviewError{ExitCode: 1, ErrorLine: "Error Util.cpp:81: --rcon-password abcsecret Error in assignID: x with name 'y' does not exist. It was removed by hunter2-rcon."}
	if r, _ := RunFailureReason(pe, pw); strings.Contains(r.Mod+r.Said, "hunter2") || strings.Contains(r.Said, "abcsecret") {
		t.Errorf("a secret was shown: %+v", r)
	}
	pe = &PreviewError{ExitCode: 1, ErrorLine: "Error Util.cpp:81: Failed to load mod \"bad\u202ename\":", Bullets: []string{"• bad\u202ename", "    • Incompatible with " + strings.Repeat("z", 300) + "\u202e"}}
	r, _ = RunFailureReason(pe)
	if r.Mod != "badname" || strings.ContainsRune(r.OtherMod, '\u202e') || len([]rune(r.OtherMod)) > maxShownModName+1 {
		t.Errorf("names: mod %q other %q", r.Mod, r.OtherMod)
	}
}

// SPEC 5.6, 8.7: the mod a data-stage clash or a mod's own error names is
// the mod CrashedMod gives, from the real game's output. A message whose
// reason is on the lines under it names none: for a missing dependency the
// fix is to install it, not to remove the mod that needs it.
func TestCrashedModNamesAClash(t *testing.T) {
	for _, tc := range []struct{ fixture, want string }{
		{"2.0.77/modsettings-mod-conflict.log", "fmremover"},
		{"2.1.24/modsettings-mod-conflict.log", "fmremover"},
		{"1.1.110/modsettings-mod-conflict.log", "fmremover"},
		{"2.1.24/modsettings-mod-lua-error.log", "fmbrokenlua"},
		{"2.1.24/modsettings-mod-incompatible.log", ""},
		{"2.0.77/run-mod-missing-dep.log", ""},
		{"2.1.24/run-mod-missing-dep.log", ""},
	} {
		if got := CrashedMod(crashRun(t, capturedRun(t, tc.fixture), 1)); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.fixture, got, tc.want)
		}
	}
}

// The failed run keeps the bullet lines of its first error's message, and
// only those, bounded (SPEC 14.1).
func TestPreviewErrorKeepsTheMessagesBullets(t *testing.T) {
	var pe *PreviewError
	if err := crashRun(t, capturedRun(t, "2.1.24/modsettings-mod-incompatible.log"), 1); !errors.As(err, &pe) {
		t.Fatalf("%v is not a *PreviewError", err)
	}
	if want := []string{"• fmexcl", "• Incompatible with fmneeder"}; strings.Join(pe.Bullets, "|") != strings.Join(want, "|") {
		t.Errorf("bullets %q, want %q", pe.Bullets, want)
	}
	log := []string{`   0.013 Error Util.cpp:81: Failed to load mods: `}
	for range maxErrorBullets/2 + 10 {
		log = append(log, "• m", "    • Incompatible Factorio version (current: 2.1, required: 2.0)")
	}
	log = append(log, "   0.5 Goodbye", "• later")
	if err := crashRun(t, log, 1); !errors.As(err, &pe) {
		t.Fatalf("%v is not a *PreviewError", err)
	}
	if len(pe.Bullets) != maxErrorBullets || slices.Contains(pe.Bullets, "• later") {
		t.Errorf("kept %d bullets, want %d and none after the message", len(pe.Bullets), maxErrorBullets)
	}
}

// SPEC 14.6, 14.8: the game's error line can carry a mod's own text, so
// what a page or webhook shows of it loses the characters that reorder or
// hide text and long runs of combining marks, as a mod's name does.
func TestSaidLosesHiddenCharacters(t *testing.T) {
	line := "Error Util.cpp:81: Failed to load mod \"a\": __a__/data.lua:1: left\u202eright \x1b[31mred\u200bzero e\u0301\u0301\u0301\u0301 tab\there"
	r, ok := RunFailureReason(&PreviewError{ExitCode: 1, ErrorLine: line})
	if !ok {
		t.Fatal("not a game failure")
	}
	for _, bad := range []rune{'\u202e', '\x1b', '\u200b', '\t'} {
		if strings.ContainsRune(r.Said, bad) {
			t.Errorf("said %q holds %U", r.Said, bad)
		}
	}
	if !strings.Contains(r.Said, "e\u0301\u0301 ") || strings.Contains(r.Said, "\u0301\u0301\u0301") {
		t.Errorf("said %q keeps more than two combining marks in a row", r.Said)
	}
	if !strings.Contains(r.Said, "leftright [31mredzero") || !strings.Contains(r.Said, "tab here") {
		t.Errorf("said %q lost the text around the hidden characters", r.Said)
	}
}

// SPEC 8.7, 14.6: a player's chat line holding the game's words for a
// clash or a missing dependency names nothing; the mod's error after it is
// the reason.
func TestChatLinesNeverSetTheKind(t *testing.T) {
	run := capturedRun(t, "2.1.24/run-mod-runtime-error.log")
	at := slices.IndexFunc(run, func(l string) bool { return strings.Contains(l, " Error ") })
	if at < 0 {
		t.Fatal("the capture has no error line")
	}
	f := readAll(run[:at], []string{
		"2026-12-15 18:00:00 [CHAT] bob: • Incompatible with everything",
		"2026-12-15 18:00:01 [CHAT] bob: Error Util.cpp:81: Error in assignID: technology with name 'x' does not exist. It was removed by bob.",
		"2026-12-15 18:00:02 [CHAT] bob: • Missing required dependency sanity",
	}, run[at:])
	r := f.reason(masking())
	if r.Kind != crashreasons.ModError || r.Mod != "Even Distribution" || r.OtherMod != "" {
		t.Errorf("got %+v", r)
	}
}

// SPEC 8.7: a one-off run of a world with many mods made for another
// Factorio counts every one, as a start does.
func TestRunFailureReasonCountsEveryOldMod(t *testing.T) {
	log := []string{`   0.013 Error Util.cpp:81: Failed to load mods: `}
	for i := range 50 {
		log = append(log, fmt.Sprintf("• oldmod%d", i), "    • Incompatible Factorio version (current: 2.1, required: 2.0)")
	}
	r, ok := RunFailureReason(crashRun(t, log, 1))
	if !ok || r.Kind != crashreasons.ModsForOtherVersion || r.Mods != 50 {
		t.Errorf("got %+v ok %v, want 50 mods", r, ok)
	}
	f := readAll(log)
	if start := f.reason(masking()); start.Mods != r.Mods {
		t.Errorf("a start counted %d, the one-off run %d", start.Mods, r.Mods)
	}
}

// SPEC 14.1: each bullet a failed run keeps is short, whatever a mod wrote.
func TestPreviewErrorCutsEachBullet(t *testing.T) {
	var pe *PreviewError
	log := []string{`   0.013 Error Util.cpp:81: Failed to load mod "a": `, "• " + strings.Repeat("a", 5000)}
	if err := crashRun(t, log, 1); !errors.As(err, &pe) {
		t.Fatalf("%v is not a *PreviewError", err)
	}
	if len(pe.Bullets) != 1 || len([]rune(pe.Bullets[0])) > maxBulletText {
		t.Errorf("kept %d bullets, the first %d characters", len(pe.Bullets), len([]rune(pe.Bullets[0])))
	}
}

// SPEC 8.7: the game's words under a message are added to Said only when
// the message names the one mod they are about; under a message about
// several mods, the first reason may not be the one that set the kind.
func TestSaidTakesAReasonOnlyForOneMod(t *testing.T) {
	f := readAll([]string{
		`   0.013 Error Util.cpp:81: Failed to load mods: `,
		"• a",
		"    • Incompatible with b",
		"• c",
		"    • Missing required dependency d >= 1.0.0",
	})
	if r := f.reason(masking()); r.Kind != crashreasons.ModMissingDependency || r.Said != "Failed to load mods:" || r.Mod != "" || r.OtherMod != "" {
		t.Errorf("got %+v", r)
	}
}

// SPEC 14.8: a secret is masked whether it holds a hidden character itself
// or a mod's text splits it with one.
func TestSaidMasksSecretsAroundHiddenCharacters(t *testing.T) {
	joined := secret.New("pass\u200dword")
	plain := secret.New("hunter2")
	line := "Error Util.cpp:81: Failed to load mod \"a\": __a__/data.lua:1: pass\u200dword hun\u200bter2"
	r, ok := RunFailureReason(&PreviewError{ExitCode: 1, ErrorLine: line}, joined, plain)
	if !ok {
		t.Fatal("not a game failure")
	}
	for _, leak := range []string{"password", "pass", "hunter2", "hunter"} {
		if strings.Contains(r.Said, leak) {
			t.Errorf("said %q shows %q", r.Said, leak)
		}
	}
}

// SPEC 5.6, 8.7: a mod's own data-stage error names that mod, even when its
// text claims another mod removed something.
func TestCrashedModPrefersTheModsOwnError(t *testing.T) {
	err := &PreviewError{ExitCode: 1, ErrorLine: `Failed to load mod "evil": technology with name 'x' does not exist. It was removed by victim`}
	if got := CrashedMod(err); got != "evil" {
		t.Errorf("CrashedMod = %q, want evil", got)
	}
}
