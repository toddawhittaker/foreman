package web

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/game/crashreasons"
	"github.com/toddawhittaker/foreman/internal/world"
)

var (
	msgT0 = time.Date(2026, 11, 4, 10, 0, 0, 0, time.UTC)
	msgT1 = msgT0.Add(5 * time.Minute)
)

// refusal is the pre-start check refusing a start before it began, as
// Start returns it.
func refusal(anyway bool) error {
	return game.Refusal(&game.PrecheckError{Check: world.PreCheck{Problems: []world.Problem{
		{Kind: world.ProblemModMissing, Text: "A mod is missing.", Mods: []string{"m"}, StartAnyway: anyway}}}})
}

// errSaveNewer is a plain refusal, with no "Start anyway": the pre-start
// check's answer, before a start began, to a save newer than the world's
// game (SPEC 7.4).
var errSaveNewer = game.Refusal(&game.PrecheckError{Check: world.PreCheck{Problems: []world.Problem{{Kind: world.ProblemSaveNewer,
	Save: "base.zip", SaveVersion: "2.1.24", GameVersion: "2.1.20",
	Text: "The save base.zip was made by Factorio 2.1.24, newer than this world's Factorio 2.1.20. An older game cannot load it."}}}})

// SPEC 8.7: the crash message names the game's reason and links to the full
// log on the Console page, and shows no raw log lines.
func TestCrashMessageNamesReasonAndLinksConsole(t *testing.T) {
	html := controlHTML(t, serverCase(game.StateCrashLooping, func(p *ServerPage) {
		p.Status.Crash = game.LoadReason{Said: "Opening zip failed"}
	}))
	for _, want := range []string{`<p class="crash-said">Factorio said: <span lang="en">Opening zip failed</span>.</p>`, `href="/worlds/base/console"`} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in\n%s", want, html)
		}
	}
	if strings.Contains(html, "<pre>") {
		t.Error("the crash message still pastes log lines")
	}
	unknown := controlHTML(t, serverCase(game.StateCrashed, func(*ServerPage) {}))
	if !strings.Contains(unknown, "Foreman could not tell why from the log.") {
		t.Errorf("an unknown reason is not said:\n%s", unknown)
	}
}

// SPEC 8.7: a crash loop caused by a mod's non-recoverable error names the
// mod and its version, and says a mod failed, instead of saying Foreman
// could not tell why.
func TestCrashLoopNamesTheModThatCausedAnError(t *testing.T) {
	html := controlHTML(t, serverCase(game.StateCrashLooping, func(p *ServerPage) {
		p.Status.Crash = game.LoadReason{Kind: crashreasons.ModError, Said: "The mod Even Distribution (2.1.0) caused a non-recoverable error"}
	}))
	// The cause comes first and what Factorio said last, as on a failed
	// start and a one-off run (SPEC 8.17).
	cause := strings.Index(html, `<p class="crash-cause">A mod stopped the game.</p>`)
	said := strings.Index(html, `<p class="crash-said">Factorio said: <span lang="en">The mod Even Distribution (2.1.0) caused a non-recoverable error</span>.</p>`)
	if cause < 0 || said < cause || !strings.Contains(html, "so Foreman stopped it.</p>") {
		t.Errorf("want the crash, then the cause, then what Factorio said, in\n%s", html)
	}
	if strings.Contains(html, "could not tell why") {
		t.Errorf("a named reason still says Foreman could not tell why:\n%s", html)
	}
}

// A crash loop, or a start the check refused, shows why a start will not run
// and offers only a plain retry, not the main Start button.
func TestStartBlocked(t *testing.T) {
	cases := []struct {
		name    string
		page    ServerPage
		blocked bool
	}{
		{"stopped", serverCase(game.StateStopped, func(*ServerPage) {}), false},
		{"crash loop", serverCase(game.StateCrashLooping, func(*ServerPage) {}), true},
		{"refused start", serverCase(game.StateStopped, func(p *ServerPage) {
			p.Result, p.HaveResult = actionResult{Action: game.AuditStart, Err: refusal(false)}, true
		}), true},
		{"newer save", serverCase(game.StateStopped, func(p *ServerPage) {
			p.Result, p.HaveResult = actionResult{Action: game.AuditRestart, Err: errSaveNewer}, true
		}), true},
		{"image missing", serverCase(game.StateStopped, func(p *ServerPage) {
			p.Result, p.HaveResult = actionResult{Action: game.AuditStart, Err: game.ErrImageMissing}, true
		}), false},
		// The check after a restart's stop fails the restart rather than
		// refusing it, and a Start is refused the same way (SPEC 7.4).
		{"restart's check after the stop", serverCase(game.StateStopped, func(p *ServerPage) {
			p.Result, p.HaveResult = actionResult{Action: game.AuditRestart, Err: errors.Unwrap(errSaveNewer)}, true
		}), true},
		{"update's check after the version", serverCase(game.StateStopped, func(p *ServerPage) {
			p.Result, p.HaveResult = actionResult{Action: game.AuditUpdate, Version: "2.1.24", Err: errors.Unwrap(errSaveNewer)}, true
		}), true},
		// A refused update changed nothing, so the world's own Start may work.
		{"refused update", serverCase(game.StateStopped, func(p *ServerPage) {
			p.Result, p.HaveResult = actionResult{Action: game.AuditUpdate, Version: "2.1.25", Err: errSaveNewer}, true
		}), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			html := controlHTML(t, c.page)
			if got := !c.page.StartBlocked().IsZero(); got != c.blocked {
				t.Fatalf("blocked = %v, want %v", got, c.blocked)
			}
			if c.blocked != strings.Contains(html, ">Try to start again<") || c.blocked == strings.Contains(html, ">Start server<") {
				t.Errorf("wrong start button in\n%s", html)
			}
			// A crash loop says what to do in its own box, with no second
			// note repeating it.
			why := "<strong>Note:</strong> "
			if c.page.CrashLooping() {
				why = "then try to start it again."
				if strings.Contains(html, "<strong>Note:</strong>") {
					t.Errorf("a crash loop still adds a note:\n%s", html)
				}
			}
			if c.blocked && !strings.Contains(html, why) {
				t.Errorf("no reason given in\n%s", html)
			}
		})
	}
}

// DESIGN 7.3: a refusal that offers a choice is a warning; a plain one is an
// error, on the page and when read out.
func TestRefusalLabelByKind(t *testing.T) {
	for _, anyway := range []bool{true, false} {
		p := serverCase(game.StateStopped, func(p *ServerPage) {
			p.Result, p.HaveResult = actionResult{Action: game.AuditStart, Err: refusal(anyway)}, true
		})
		word, class := "Error:", "message--error"
		if anyway {
			word, class = "Warning:", "message--warning"
		}
		html := controlHTML(t, p)
		if !strings.Contains(html, `class="message `+class+`"`) || !strings.Contains(html, "<strong>"+word+"</strong>") {
			t.Errorf("anyway %v: want %s in\n%s", anyway, word, html)
		}
		if got := english(resultAnnouncement(p)); !strings.HasPrefix(got, word+" ") {
			t.Errorf("anyway %v: announced %q", anyway, got)
		}
	}
}

// Only the latest message leads: a crash after a refusal comes first and the
// refusal is marked earlier with its time; a crash before it is marked
// earlier; a failed switch a later refusal supersedes is dropped.
func TestLatestMessageLeads(t *testing.T) {
	refused := func(crash time.Time) ServerPage {
		return serverCase(game.StateCrashLooping, func(p *ServerPage) {
			p.Status.LastCrash = crash
			p.Result, p.HaveResult = actionResult{Action: game.AuditRestart, Err: errSaveNewer, At: msgT0}, true
		})
	}
	html := controlHTML(t, refused(msgT1))
	crash, ref := strings.Index(html, "game crashed"), strings.Index(html, "newer than this world")
	if crash < 0 || ref < 0 || crash > ref {
		t.Errorf("the newer crash does not lead:\n%s", html)
	}
	if !strings.Contains(html, "Earlier, at <time datetime=\"2026-11-04T10:00:00Z\">") {
		t.Errorf("the older refusal is not marked earlier:\n%s", html)
	}
	html = controlHTML(t, refused(msgT0.Add(-time.Minute)))
	crash, ref = strings.Index(html, "game crashed"), strings.Index(html, "newer than this world")
	if crash < ref || !strings.Contains(html, "Earlier, at <time datetime=\"2026-11-04T09:59:00Z\">") {
		t.Errorf("the older crash is not after the refusal and marked earlier:\n%s", html)
	}

	stale := serverCase(game.StateStopped, func(p *ServerPage) {
		p.Status.Operation = &game.Operation{Action: game.AuditSwitch, Done: true, Error: "the game did not start",
			Switch: &game.SwitchInfo{From: "base", To: "second"}, Steps: []game.Step{{Name: game.StepLoad, State: game.StepFailed}}}
		p.Result, p.HaveResult = actionResult{Action: game.AuditSwitch, Err: game.ErrSwitchTargetRunning, Target: "second", At: msgT1}, true
	})
	html = controlHTML(t, stale)
	// The refusal shows its own one-step list (SPEC 7.3), so look for the
	// superseded operation's failure and its Load step instead of any list.
	if strings.Contains(html, "The switch") || strings.Contains(html, "Nothing was switched") ||
		strings.Contains(html, "the game did not start") || strings.Contains(html, game.StepLoad) {
		t.Errorf("the superseded failed switch is still shown:\n%s", html)
	}
	if !strings.Contains(html, "already has a game running") {
		t.Errorf("the new refusal is not shown:\n%s", html)
	}
}

// SPEC 8.7, 8.9, 14.6: a mod's error names the mod the game's log named,
// by its title, in the same box as the crash, once it matches one of the
// world's own mods, and keeps the plain sentence otherwise. The title is
// the mod author's text, so it is escaped.
func TestCrashCauseNamesTheFailedMod(t *testing.T) {
	installed := []world.InstalledMod{{Name: "even-distribution", Title: `Even <b>Distribution</b>`, Version: "2.1.0"}}
	for _, st := range []game.State{game.StateCrashed, game.StateCrashLooping} {
		html := controlHTML(t, serverCase(st, func(p *ServerPage) {
			p.Status.Crash = game.LoadReason{Kind: crashreasons.ModError, Mod: "even-distribution"}
			p.CrashMods = installed
		}))
		wantAll(t, string(st), html,
			`<p class="crash-cause">The mod <span class="ident" translate="no">Even &lt;b&gt;Distribution&lt;/b&gt;</span> stopped the game.</p>`)
		wantNone(t, string(st), html, "<b>Distribution", "A mod stopped the game.")
	}
	html := controlHTML(t, serverCase(game.StateCrashLooping, func(p *ServerPage) { p.Status.Crash = game.LoadReason{Kind: crashreasons.ModError} }))
	wantAll(t, "a mod error naming no mod", html, `<p class="crash-cause">A mod stopped the game.</p>`)
	// A name the world does not have is the log's text alone.
	html = controlHTML(t, serverCase(game.StateCrashed, func(p *ServerPage) {
		p.Status.Crash = game.LoadReason{Kind: crashreasons.ModError, Mod: "<i>elsewhere</i>"}
		p.CrashMods = installed
	}))
	wantAll(t, "a mod the world lacks", html, `<p class="crash-cause">A mod stopped the game.</p>`)
	wantNone(t, "a mod the world lacks", html, "elsewhere")

	// A failed start names the world's own mod the same way, once the
	// world's mods are read (SPEC 7.3, 8.7).
	err := &game.StartError{Kind: game.StartLoadFailed, Reason: game.LoadReason{Kind: crashreasons.ModError, Mod: "brokenlua"}}
	if got := english(startErrorMsg(err, nil)); !strings.Contains(got, "A mod stopped the game.") || strings.Contains(got, "brokenlua") {
		t.Errorf("a failed start with no mods read says %q", got)
	}
}

// SPEC 7.3, 8.7, 14.6: a start that fails on a mod's error names the
// world's mod on the Server page, as a crash of the same world does, by
// its title, matched by the title and version a control-stage error gives.
func TestFailedStartNamesTheMod(t *testing.T) {
	installed := []world.InstalledMod{{Name: "even-distribution", Title: `Even <b>Distribution</b>`, Version: "2.1.0"}}
	reason := game.LoadReason{Kind: crashreasons.ModError, Mod: "Even <b>Distribution</b>", Said: "The mod Even <b>Distribution</b> (2.1.0) caused a non-recoverable error"}
	err := &game.StartError{Kind: game.StartStopped, Reason: reason}
	named := `The mod <span class="ident" translate="no">Even &lt;b&gt;Distribution&lt;/b&gt;</span> stopped the game.`
	html := controlHTML(t, serverCase(game.StateStopped, func(p *ServerPage) {
		p.Result, p.HaveResult = actionResult{Action: game.AuditStart, Err: err, At: msgT1}, true
		p.ResultMods = installed
	}))
	wantAll(t, "a failed start", html, named)
	wantNone(t, "a failed start", html, "A mod stopped the game.")
	// The crash box words the same reason alike.
	crash := controlHTML(t, serverCase(game.StateCrashed, func(p *ServerPage) {
		p.Status.Crash = reason
		p.CrashMods = installed
	}))
	wantAll(t, "a crash", crash, named)
	// A clash names both mods on a failed start too.
	clash := &game.StartError{Kind: game.StartStopped, Reason: game.LoadReason{Kind: crashreasons.ModConflict, Mod: "fmexcl", OtherMod: "fmneeder", Said: `Failed to load mod "fmexcl": Incompatible with fmneeder`}}
	if got := english(startErrorMsg(clash, clashMods)); !strings.Contains(got, "The mod Exclusive cannot run with Needer.") {
		t.Errorf("a failed start on a clash says %q", got)
	}
}

// SPEC 8.7, 8.17: a mod change or an update whose restart fails on a mod's
// error names the mod, as a failed start does.
func TestFailedRestartAfterAModChangeNamesTheMod(t *testing.T) {
	installed := []world.InstalledMod{{Name: "even-distribution", Title: "Even Distribution", Version: "2.1.0"}}
	err := &game.StartError{Kind: game.StartStopped, Reason: game.LoadReason{Kind: crashreasons.ModError, Mod: "even-distribution", Said: `Failed to load mod "even-distribution": boom`}}
	named := `The mod <span class="ident" translate="no">Even Distribution</span> stopped the game.`
	html := controlHTML(t, serverCase(game.StateStopped, func(p *ServerPage) {
		p.Result, p.HaveResult = actionResult{Action: game.AuditMods, Err: err, At: msgT1}, true
		p.ResultMods = installed
	}))
	wantAll(t, "a failed restart after a mod change", html, named)
	wantNone(t, "a failed restart after a mod change", html, "A mod stopped the game.")
	if got := english(modFailure(actionResult{Action: game.AuditMods, Err: err}, "base", "Base", game.StateStopped, PathServer, true, installed).Message); !strings.Contains(got, "The mod Even Distribution stopped the game.") {
		t.Errorf("the Mods tab says %q", got)
	}
	if got := english(startFailureText(err, installed)); !strings.Contains(got, "The mod Even Distribution stopped the game.") {
		t.Errorf("an update's failed restart says %q", got)
	}
}

// SPEC 17.9, DESIGN "Empty states": with no active world the Server page
// names the ways to make one and offers each as a control, Generate first.
func TestNoWorldServerPagePointsAtGenerate(t *testing.T) {
	html := pageHTML(t, ServerPage{})
	wantAll(t, "the empty Server page", html,
		"Generate a new world, or import one",
		`href="`+PathGenerate+`" class="button button--primary" id="none-generate"`,
		`href="`+PathImport+`" class="button" id="none-import"`)
	if strings.Index(html, `id="none-generate"`) > strings.Index(html, `id="none-import"`) {
		t.Error("Import comes before Generate")
	}
}
