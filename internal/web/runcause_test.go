package web

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/fakegame"
	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/game/crashreasons"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/mods"
	"github.com/toddawhittaker/foreman/internal/resource"
	"github.com/toddawhittaker/foreman/internal/territory"
	"github.com/toddawhittaker/foreman/internal/world"
)

// dockerTime and gameSeconds are Docker's time and the game's seconds before
// a captured line.
var (
	dockerTime  = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\S+Z `)
	gameSeconds = regexp.MustCompile(`^\s*\d+\.\d+ `)
)

// fixtureRun is the failed run a real capture under internal/game/testdata
// gives, as the game package reads one (PreviewError): the first error line
// without its time, and the bullet lines of its message.
func fixtureRun(t *testing.T, rel string) *game.PreviewError {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "game", "testdata", filepath.FromSlash(rel))) //nolint:gosec // a fixed test fixture
	if err != nil {
		t.Fatal(err)
	}
	pe := &game.PreviewError{ExitCode: 1}
	for l := range strings.Lines(string(b)) {
		l = strings.TrimSpace(strings.TrimSuffix(l, "\n"))
		bare := strings.TrimSpace(gameSeconds.ReplaceAllString(dockerTime.ReplaceAllString(l, ""), ""))
		switch {
		case pe.ErrorLine == "" && strings.HasPrefix(bare, "Error ") && strings.Contains(bare, ".cpp:"):
			pe.ErrorLine = bare
		case pe.ErrorLine != "" && strings.HasPrefix(bare, "•"):
			pe.Bullets = append(pe.Bullets, bare)
		}
	}
	if pe.ErrorLine == "" {
		t.Fatalf("%s has no error line", rel)
	}
	return pe
}

// ident is a mod's name as a page marks it up.
func ident(s string) string { return `<span class="ident" translate="no">` + s + `</span>` }

// keptModSettingsRun wraps a failed run as the mod settings run returns it.
func keptModSettingsRun(pe *game.PreviewError) error {
	return fmt.Errorf("%w: %w", game.ErrModSettingsKept, fmt.Errorf("%w: %w", game.ErrModSettingsBadOutput, pe))
}

// clashMods are a world's mods for the captured clashes: fmremover removes
// a technology fmneeder needs, and fmexcl declares fmneeder incompatible.
var clashMods = []world.InstalledMod{
	{Name: "base", Title: "Base", Version: "2.1.24", BuiltIn: true},
	{Name: "fmremover", Title: "Remover", Version: "1.0.0"},
	{Name: "fmneeder", Title: "Needer", Version: "1.0.0"},
	{Name: "fmexcl", Title: "Exclusive", Version: "1.0.0"},
	{Name: "fmbrokenlua", Version: "1.0.0"},
}

// incompatibleWith is a failed run in which fmexcl declares other
// incompatible, as the captured clash words it.
func incompatibleWith(other string) *game.PreviewError {
	return &game.PreviewError{ExitCode: 1, ErrorLine: `Error Util.cpp:81: Failed to load mod "fmexcl": `, Bullets: []string{"• fmexcl", "• Incompatible with " + other}}
}

// SPEC 5.6, 8.7, 9.6, 14.6: a failed run names the world's own mods its
// output names, with the Mods tab linked, and worded as the game's report;
// when it names none of them, a plain sentence and then Factorio's line.
// Out of memory and other errors keep the caller's words.
func TestRunFailureMsg(t *testing.T) {
	remover, exclusive, needer := ident("Remover"), ident("Exclusive"), ident("Needer")
	lead := i18n.M("mods.settings.edit.run.game_failed")
	mods := `<a href="/worlds/w1/mods">Mods tab</a>`
	cases := []struct {
		name      string
		installed []world.InstalledMod
		err       error
		ok        bool
		want      []string
		not       []string
	}{
		{"removed", clashMods, keptModSettingsRun(fixtureRun(t, "2.1.24/modsettings-mod-conflict.log")), true,
			[]string{"The game stopped while it read the mods&#39; settings.", "Factorio reports that the mod " + remover + " removed something another mod needs.", "Disable " + remover + " or the mod that needs it on the world&#39;s " + mods},
			[]string{"Factorio said", "assignID"}},
		{"removed, 1.1", clashMods, fixtureRun(t, "1.1.110/modsettings-mod-conflict.log"), true,
			[]string{"the mod " + remover + " removed something another mod needs", mods}, nil},
		{"incompatible", clashMods, fixtureRun(t, "2.0.77/modsettings-mod-incompatible.log"), true,
			[]string{"Factorio reports that the mod " + exclusive + " cannot run with " + needer + ".", "Disable one of them on the world&#39;s " + mods}, nil},
		{"incompatible, other not installed", []world.InstalledMod{clashMods[0], clashMods[3]}, fixtureRun(t, "2.1.24/modsettings-mod-incompatible.log"), true,
			[]string{"Factorio reports that the mod " + exclusive + " cannot run with another mod.", "Disable " + exclusive + " or the other mod on the world&#39;s " + mods},
			[]string{"Factorio said", "fmneeder"}},
		{"incompatible with a built-in mod", []world.InstalledMod{clashMods[3], {Name: "space-age", Title: "Space Age", Version: "2.1.24", BuiltIn: true}}, incompatibleWith("space-age"), true,
			[]string{"Factorio reports that the mod " + exclusive + " cannot run with " + ident("Space Age") + ".", mods}, nil},
		{"lua error, untitled", clashMods, fixtureRun(t, "2.1.24/modsettings-mod-lua-error.log"), true,
			[]string{"Factorio reports that the mod " + ident("fmbrokenlua") + " stopped the game.", mods}, nil},
		{"not the world's mod", []world.InstalledMod{clashMods[0], clashMods[2]}, fixtureRun(t, "2.1.24/modsettings-mod-conflict.log"), true,
			[]string{"Two mods clash", `Factorio said: <span lang="en">Error in assignID: technology with name &#39;fmneeder-base&#39; does not exist. It was removed by fmremover</span>.`},
			[]string{mods, "Factorio reports"}},
		{"built-in mod", []world.InstalledMod{{Name: "fmremover", BuiltIn: true}}, fixtureRun(t, "2.1.24/modsettings-mod-conflict.log"), true,
			[]string{"Factorio said"}, []string{mods}},
		{"missing dependency", clashMods, fixtureRun(t, "2.1.24/run-mod-missing-dep.log"), true,
			[]string{"A mod needs another mod that is not installed.", "Factorio said: <span lang=\"en\">Failed to load mod &#34;needsdep&#34;: Missing required dependency nonexistent-mod &gt;= 1.0.0</span>."},
			[]string{mods}},
		{"unknown", nil, &game.PreviewError{ExitCode: 1, ErrorLine: "Error Util.cpp:81: the fake game was told to fail"}, true,
			[]string{`Factorio said: <span lang="en">the fake game was told to fail</span>.`}, nil},
		{"nothing said", nil, &game.PreviewError{ExitCode: 1}, true, nil, []string{"Factorio said"}},
		{"out of memory", clashMods, &game.PreviewError{ExitCode: 137, OOM: true}, false, nil, []string{"Factorio"}},
		{"timeout", clashMods, game.ErrModSettingsTimeout, false, nil, []string{"Factorio"}},
		{"other", clashMods, errors.New("boom"), false, nil, []string{"Factorio"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			msg, ok := runFailureMsg(lead, "w1", tc.installed, tc.err)
			if ok != tc.ok {
				t.Fatalf("ok %v, want %v", ok, tc.ok)
			}
			got := string(i18n.English.FormatHTML(msg))
			if !strings.HasPrefix(got, "The game stopped while it read the mods&#39; settings.") {
				t.Errorf("the lead is not first: %s", got)
			}
			wantIn(t, tc.name, got, tc.want...)
			for _, n := range tc.not {
				if strings.Contains(got, n) {
					t.Errorf("%q in %s", n, got)
				}
			}
			// Every language has the words (SPEC 22.5).
			for _, l := range i18n.Languages {
				if l.Tag.Format(msg) == "" {
					t.Errorf("%s: empty", l.Tag)
				}
			}
		})
	}
}

// SPEC 14.1, 14.6: a mod's title and the game's line reach the page
// escaped, and a mod is named only once the world's own mod matches it.
func TestRunFailureMsgEscapes(t *testing.T) {
	installed := []world.InstalledMod{{Name: "fmremover", Title: evilTitle, Version: "1.0.0"}}
	msg, _ := runFailureMsg(i18n.M("mods.settings.edit.run.game_failed"), "w1", installed, fixtureRun(t, "2.1.24/modsettings-mod-conflict.log"))
	got := string(i18n.English.FormatHTML(msg))
	if strings.Contains(got, "<img") || !strings.Contains(got, html.EscapeString(evilTitle)) {
		t.Errorf("not escaped: %s", got)
	}
	said := &game.PreviewError{ExitCode: 1, ErrorLine: "Error Util.cpp:81: <script>alert(1)</script>"}
	msg, _ = runFailureMsg(i18n.M("mods.settings.edit.run.game_failed"), "w1", nil, said)
	if got := string(i18n.English.FormatHTML(msg)); strings.Contains(got, "<script") || !strings.Contains(got, "&lt;script&gt;") {
		t.Errorf("the game's line not escaped: %s", got)
	}
}

// SPEC 5.6, 8.7: the planet list's warning keeps its Remove offer for a
// mod the game's clash names, one for each mod it names, and shows
// Factorio's line when no mod of the world is named.
func TestBuiltinFailureNamesAClash(t *testing.T) {
	cases := []struct {
		name, key string
		err       error
		remove    []string
		said      bool
	}{
		{"removed", "newmap.builtin.mod_conflict", keptModSettingsRun(fixtureRun(t, "2.1.24/modsettings-mod-conflict.log")), []string{"fmremover"}, false},
		{"incompatible", "newmap.builtin.mod_conflict_with", keptModSettingsRun(fixtureRun(t, "2.1.24/modsettings-mod-incompatible.log")), []string{"fmexcl", "fmneeder"}, false},
		{"lua error", "newmap.builtin.mod_failed", keptModSettingsRun(fixtureRun(t, "2.0.77/modsettings-mod-lua-error.log")), []string{"fmbrokenlua"}, false},
		{"missing dependency", "newmap.builtin.failed_kept", keptModSettingsRun(fixtureRun(t, "2.1.24/run-mod-missing-dep.log")), nil, true},
		{"incompatible, other not installed", "newmap.builtin.mod_conflict_other", keptModSettingsRun(incompatibleWith("elsewhere")), []string{"fmexcl"}, false},
		// Only the world's own mod is offered for removal.
		{"incompatible with a built-in mod", "newmap.builtin.mod_conflict_with", keptModSettingsRun(incompatibleWith("base")), []string{"fmexcl"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			why, fixes, failed := builtinFailure(clashMods, "w1", tc.err)
			if !failed || !wantKey(why, tc.key) {
				t.Fatalf("key %q (failed %v), want %q", why.Key, failed, tc.key)
			}
			if len(fixes) != len(tc.remove) {
				t.Fatalf("fixes %+v, want %v", fixes, tc.remove)
			}
			for i, name := range tc.remove {
				if want := kindPlanPath("w1", mods.KindRemove, name); fixes[i].Path != want || !fixes[i].Plan {
					t.Errorf("fix %d: %+v, want %s", i, fixes[i], want)
				}
			}
			got := string(i18n.English.FormatHTML(why))
			if strings.Contains(got, "Factorio said") != tc.said {
				t.Errorf("Factorio said shown: %v, want %v: %s", !tc.said, tc.said, got)
			}
		})
	}
	// Not kept: the plain sentence, then Factorio's line.
	why, fixes, _ := builtinFailure(clashMods, "w1", &game.PreviewError{ExitCode: 1, ErrorLine: "Error Util.cpp:81: boom"})
	if got := i18n.English.Format(why); fixes != nil || !strings.HasPrefix(got, i18n.English.T("newmap.builtin.failed")) || !strings.HasSuffix(got, "Factorio said: boom.") {
		t.Errorf("not kept: %q %+v", got, fixes)
	}
}

// SPEC 5.6, 17.1: when a clash's two mods share a title, each Remove names
// its mod by its name, so no two links on the page read alike.
func TestBuiltinFailureTellsTwinTitlesApart(t *testing.T) {
	twins := []world.InstalledMod{
		{Name: "fmexcl", Title: "Twin", Version: "1.0.0"},
		{Name: "fmneeder", Title: "Twin", Version: "1.0.0"},
	}
	_, fixes, _ := builtinFailure(twins, "w1", keptModSettingsRun(fixtureRun(t, "2.1.24/modsettings-mod-incompatible.log")))
	if len(fixes) != 2 {
		t.Fatalf("fixes %+v", fixes)
	}
	a, b := i18n.English.Format(fixes[0].Label), i18n.English.Format(fixes[1].Label)
	if a == b || !strings.Contains(a, "fmexcl") || !strings.Contains(b, "fmneeder") {
		t.Errorf("labels %q and %q", a, b)
	}
	// Titles that differ stay as they are.
	_, fixes, _ = builtinFailure(clashMods, "w1", keptModSettingsRun(fixtureRun(t, "2.1.24/modsettings-mod-incompatible.log")))
	if got := i18n.English.Format(fixes[0].Label); !strings.Contains(got, "Exclusive") {
		t.Errorf("label %q", got)
	}
}

// wantKey says msg is key, or a failed run's sentence key followed by the
// game's cause.
func wantKey(msg i18n.Msg, key string) bool {
	if first, ok := msg.Args["first"].(i18n.Msg); msg.Key == "server.join" && ok {
		return first.Key == key
	}
	return msg.Key == key
}

// SPEC 8.7, 8.10: a clash between mods on the server's start and crash
// messages names the world's mods as a notification does: the mod that
// declares another incompatible and that one, the mod that cannot run with
// one the world lacks, or the mod that removed what another needs. A clash
// naming none of the world's own mods keeps the plain words.
func TestCrashCauseNamesAClash(t *testing.T) {
	exclusive, needer, remover := ident("Exclusive"), ident("Needer"), ident("Remover")
	for _, tc := range []struct {
		name string
		r    game.LoadReason
		want string
	}{
		{"incompatible", game.LoadReason{Kind: "mod-conflict", Mod: "fmexcl", OtherMod: "fmneeder"}, "The mod " + exclusive + " cannot run with " + needer + "."},
		{"incompatible with a mod the world lacks", game.LoadReason{Kind: "mod-conflict", Mod: "fmexcl", OtherMod: "elsewhere"}, "The mod " + exclusive + " cannot run with another mod."},
		{"removed", game.LoadReason{Kind: "mod-conflict", Mod: "fmremover"}, "The mod " + remover + " removed something another mod needs."},
		{"not the world's", game.LoadReason{Kind: "mod-conflict", Mod: "elsewhere", OtherMod: "fmneeder"}, i18n.English.T("crash.kind.mod_conflict")},
		{"no mod named", game.LoadReason{Kind: "mod-conflict"}, i18n.English.T("crash.kind.mod_conflict")},
	} {
		if got := string(i18n.English.FormatHTML(crashCause(tc.r, clashMods))); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
	// With no mods read, nothing is named.
	if c := crashCause(game.LoadReason{Kind: "mod-conflict", Mod: "fmexcl", OtherMod: "fmneeder"}, nil); c.Key != "crash.kind.mod_conflict" {
		t.Errorf("no mods read: %+v", c)
	}
}

// SPEC 8.7, 14.6: the server's start and crash messages name a mod's error
// only by one of the world's own mods, by its title; a name the log gives
// that the world lacks is left out. The matching rules are
// game.WorldCrashMods's, tested there.
func TestCrashCauseNamesOnlyTheWorldsMod(t *testing.T) {
	cases := []struct {
		name      string
		r         game.LoadReason
		installed []world.InstalledMod
		want      string
	}{
		{"titled", game.LoadReason{Kind: "mod-error", Mod: "fmexcl"}, clashMods, "The mod " + ident("Exclusive") + " stopped the game."},
		{"not the world's", game.LoadReason{Kind: "mod-error", Mod: "<b>elsewhere</b>"}, clashMods, "A mod stopped the game."},
	}
	for _, tc := range cases {
		if got := string(i18n.English.FormatHTML(crashCause(tc.r, tc.installed))); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}

// SPEC 5.6, 8.7, 14.6: a failed run's mod is the one the game package's
// reason names, the same one a start and a crash name; a line the
// catalogue does not know names no mod, so the planet list offers no
// Remove for a name its text gives.
func TestRunCauseNamesOnlyTheReasonsMod(t *testing.T) {
	pe := &game.PreviewError{ExitCode: 1, ErrorLine: "Error Util.cpp:81: Error in loadMods: thing with name 'x' does not exist. It was removed by fmremover."}
	c, ok := readRunCause(clashMods, pe)
	if !ok || c.Mod != nil || c.Kind != "" {
		t.Errorf("an unknown line: %+v ok %v", c, ok)
	}
	if _, fixes, _ := builtinFailure(clashMods, "w1", keptModSettingsRun(pe)); len(fixes) != 0 {
		t.Errorf("an unknown line offers %+v", fixes)
	}
	// A path into a mod's files names nothing when the catalogue does not
	// know the line.
	pe = &game.PreviewError{ExitCode: 1, ErrorLine: "Error Util.cpp:81: __fmremover__/data.lua:1: boom"}
	if c, _ := readRunCause(clashMods, pe); c.Mod != nil {
		t.Errorf("an unknown line with a path named %+v", c.Mod)
	}
	// A control-stage error's event line names the mod by its name.
	pe = &game.PreviewError{
		ExitCode:  1,
		ErrorLine: `Error ServerMultiplayerManager.cpp:85: MultiplayerManager failed: "The mod Renamed (9.9.9) caused a non-recoverable error.`,
		EventLine: "Error while running event fmexcl::on_init()",
	}
	if c, _ := readRunCause(clashMods, pe); c.Mod == nil || c.Mod.Name != "fmexcl" {
		t.Errorf("an event line: %+v", c.Mod)
	}
}

// SPEC 8.7, 8.8: every reason the catalogue names, and the two Foreman
// knows from elsewhere, has plain words on the Server page in every
// language, with a mod named and without.
func TestEveryCrashReasonHasWords(t *testing.T) {
	ids := []string{crashreasons.OutOfMemory, crashreasons.ModsForOtherVersion}
	for _, e := range crashreasons.Entries() {
		ids = append(ids, e.ID)
	}
	for _, id := range ids {
		for _, r := range []game.LoadReason{{Kind: id}, {Kind: id, Mod: "fmexcl"}, {Kind: id, Mod: "fmexcl", OtherMod: "fmneeder"}} {
			c := crashCause(r, clashMods)
			if c.IsZero() {
				t.Errorf("%s %+v: no words", id, r)
				continue
			}
			for _, l := range i18n.Languages {
				if got := l.Tag.Format(c); got == "" || strings.Contains(got, c.Key) {
					t.Errorf("%s %+v, %s: %q", id, r, l.Tag, got)
				}
			}
		}
	}
}

// failingRuns is a previewer whose every run fails with err.
type failingRuns struct{ err error }

func (f *failingRuns) Preview(context.Context, game.PreviewRequest) ([]game.PNG, error) {
	return nil, f.err
}

func (f *failingRuns) Territories(context.Context, game.PreviewRequest) (territory.Result, error) {
	return territory.Result{}, f.err
}

func (f *failingRuns) Resources(context.Context, game.PreviewRequest, string) (resource.Result, error) {
	return resource.Result{}, f.err
}

func (f *failingRuns) Chart(context.Context, game.PreviewRequest, string) (game.PNG, error) {
	return game.PNG{}, f.err
}

// SPEC 5.6, 8.7: the map preview, resource count, territories and
// real-game picture each say the game's cause in place of their own
// sentence alone: the world's clashing mods with the Mods tab linked, or
// Factorio's line when no mod of the world is named. The log holds the
// game's line (SPEC 5.6).
func TestGenerateRunsNameTheGamesCause(t *testing.T) {
	prev := &failingRuns{}
	hn := newGenerateHarness(t, prev)
	c := hn.signIn()
	withWorldCatalogue(t, cerysCatalogue(), nil)
	id := unfinishedWorld(t, hn, "2.1.24")
	installWorldMod(t, hn, id, "fmexcl", "1.0.0", "Exclusive")
	installWorldMod(t, hn, id, "fmneeder", "1.0.0", "Needer")
	hx := withHeader("HX-Request", "true")
	runs := []struct {
		name, path, lead string
		form             []string
	}{
		{"preview", PathGeneratePreview, "The game could not make the map preview.", []string{"planet", "nauvis"}},
		{"resources", pathResources, "The game could not count the resources.", []string{"planet", "nauvis"}},
		{"territories", pathTerritories, "The game could not find the demolisher territories.", []string{"planet", "vulcanus", "territories", "1"}},
		{"chart", pathChart, "Foreman could not draw this planet from a real game.", []string{"planet", "nauvis"}},
	}
	clash := fixtureRun(t, "2.1.24/run-mod-incompatible.log")
	unknown := &game.PreviewError{ExitCode: 1, ErrorLine: "Error Util.cpp:81: the fake game was told to fail"}
	for _, run := range runs {
		t.Run(run.name, func(t *testing.T) {
			prev.err = clash
			// Only this run's own log lines count, as the log is shared.
			before := len(hn.logs.String())
			body := hn.postLong(run.path, worldPreviewForm(id, run.form...), c, hx).Body.String()
			wantIn(t, run.name, body, run.lead, "message--error", "Factorio reports that the mod "+ident("Exclusive")+" cannot run with "+ident("Needer")+".",
				`<a href="/worlds/`+id+`/mods">Mods tab</a>`)
			if logged := hn.logs.String()[before:]; !strings.Contains(logged, `"said":"Failed to load mod \"fmexcl\": Incompatible with fmneeder"`) {
				t.Errorf("the game's line is not in this run's log:\n%s", logged)
			}
			prev.err = unknown
			body = hn.postLong(run.path, worldPreviewForm(id, run.form...), c, hx).Body.String()
			wantIn(t, run.name, body, run.lead, `Factorio said: <span lang="en">the fake game was told to fail</span>.`)
			if strings.Contains(body, ">Mods tab</a>") {
				t.Errorf("a Mods tab link with no mod named:\n%s", body)
			}
			// Out of memory keeps its own words.
			prev.err = &game.PreviewError{ExitCode: 137, OOM: true}
			body = hn.postLong(run.path, worldPreviewForm(id, run.form...), c, hx).Body.String()
			if !strings.Contains(body, "memory") || strings.Contains(body, "Factorio said") {
				t.Errorf("out of memory:\n%s", body)
			}
		})
	}
}

// SPEC 9.6, 5.6: the Mod settings page and step 3 of the guided Generate
// name the world's clashing mods with the Mods tab linked, or show
// Factorio's line; the download, upload and Try again stay.
func TestModSettingsRunNamesTheGamesCause(t *testing.T) {
	g := newModsRig(t, false)
	id := g.world20("Base", "fmremover_1.0.0", "fmneeder_1.0.0")
	g.writeSettingsFile(id, []byte("x"))
	link := `<a href="/worlds/` + id + `/mods">Mods tab</a>`
	for _, c := range []struct {
		name string
		err  error
		want []string
	}{
		{"clash", keptModSettingsRun(fixtureRun(t, "2.0.77/modsettings-mod-conflict.log")),
			[]string{"The game stopped while it read the mods&#39; settings.", "Factorio reports that the mod " + ident("fmremover") + " removed something another mod needs.", link}},
		{"unknown", keptModSettingsRun(&game.PreviewError{ExitCode: 1, ErrorLine: "Error Util.cpp:81: the fake game was told to fail"}),
			[]string{"The game stopped while it read the mods&#39; settings.", `Factorio said: <span lang="en">the fake game was told to fail</span>.`}},
	} {
		fakeDefs(t, nil, c.err)
		body, _ := g.settingsForm(id)
		wantIn(t, c.name, body, append(c.want, `id="act-settings-download"`, `href="/worlds/`+id+`/mods#mod-settings-replace"`, `id="act-retry"`)...)
		if c.name == "unknown" && strings.Contains(body, link) {
			t.Errorf("%s: a Mods tab link with no mod named", c.name)
		}
	}
	if !strings.Contains(g.logs.String(), `"said":"Error in assignID: technology with name 'fmneeder-base' does not exist. It was removed by fmremover."`) {
		t.Errorf("the game's line is not in the log:\n%s", g.logs.String())
	}
	// Step 3 of the guided Generate reads the same run.
	fakeDefs(t, nil, keptModSettingsRun(fixtureRun(t, "2.0.77/modsettings-mod-conflict.log")))
	g.makeNewMap(id)
	rep := g.do(http.MethodPost, flowModSettingsPath(id)+"/form", nil, http.Header{"Cookie": {g.cookie.String()}, "HX-Request": {"true"}})
	if rep.StatusCode != http.StatusOK {
		t.Fatalf("step 3: %d", rep.StatusCode)
	}
	wantIn(t, "step 3", rep.body, "Factorio reports that the mod "+ident("fmremover")+" removed something another mod needs.", link)
}

// SPEC 8.7, 8.10: the Server page names a clash's mods from the game's log
// once they are the world's, as the notification of the same crash does.
func TestServerPageNamesAClashsMods(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	g.wantRedirectHome(g.post(gamePath(id, "start"), url.Values{}))
	g.waitPage(running)
	installWorldMod(t, g.harness, id, "fmexcl", "1.0.0", "Exclusive")
	installWorldMod(t, g.harness, id, "fmneeder", "1.0.0", "Needer")
	name := game.ContainerName(id)
	for _, l := range []string{`   5.000 Error Util.cpp:81: Failed to load mod "fmexcl": `, "• fmexcl", "• Incompatible with fmneeder"} {
		g.fake.Daemon().EmitLog(name, docker.Stderr, l)
	}
	if err := g.fake.Crash(name, 1, false); err != nil {
		t.Fatal(err)
	}
	g.waitPage(`<p class="crash-cause">The mod ` + ident("Exclusive") + " cannot run with " + ident("Needer") + ".</p>")
}

// SPEC 7.3, 8.7: a start that fails while loading on a mod's error names
// the world's mod on the Server page, as a crash of the same world does.
func TestServerPageNamesAFailedStartsMod(t *testing.T) {
	fake := fakegame.New(t, fakegame.Config{Images: []string{image21}, LoadDelay: 2 * time.Second})
	g := newGameRigOn(t, fake.Host(), fake)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	g.wantRedirectHome(g.post(gamePath(id, "start"), url.Values{}))
	installWorldMod(t, g.harness, id, "fmbrokenlua", "1.0.0", "Broken Lua")
	name := game.ContainerName(id)
	line := `   0.263 Error Util.cpp:81: Failed to load mod "fmbrokenlua": __fmbrokenlua__/data.lua:1: boom`
	for deadline := time.Now().Add(10 * time.Second); !g.ctrl.ContainerUp(id); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the game never started loading")
		}
	}
	// The game fails while it loads. Restarts are held back, because a
	// restart would log a newer failure that the start would read instead.
	g.fake.HoldRestarts(name, true)
	g.fake.Daemon().EmitLog(name, docker.Stderr, line)
	if err := g.fake.Crash(name, 1, false); err != nil {
		t.Fatal(err)
	}
	g.waitPage("The mod " + ident("Broken Lua") + " stopped the game.")
}
