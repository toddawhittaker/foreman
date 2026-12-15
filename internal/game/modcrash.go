package game

import (
	"errors"
	"regexp"
	"slices"

	"github.com/toddawhittaker/foreman/internal/game/crashreasons"
	modsettingsmod "github.com/toddawhittaker/foreman/internal/game/modsettings"
	"github.com/toddawhittaker/foreman/internal/secret"
)

// modPathRE is a path into a mod in the game's log, "__<mod>__/", as an
// error in a mod's script names it (SPEC 8.7).
var modPathRE = regexp.MustCompile(`__([A-Za-z0-9][A-Za-z0-9 ._-]*?)__/`)

// eventLineRE is the line of a control-stage error that names the mod
// whose script failed, "Error while running event <mod>::<event>".
var eventLineRE = regexp.MustCompile(`^Error while running event ([A-Za-z0-9][A-Za-z0-9 ._-]*?)::`)

// nonRecoverableRE is a control-stage error line, which names the mod by its
// title and version only: "The mod <title> (<version>) caused a
// non-recoverable error."
var nonRecoverableRE = regexp.MustCompile(`The mod (.+) \(([^()\s]+)\) caused a non-recoverable error`)

// removedByRE is the data-stage error of a prototype one mod removed while
// another still needs it, which names the mod that removed it: "Error in
// assignID: <type> with name '<prototype>' does not exist. It was removed by
// <mod>." It is anchored as the catalogue's pattern is, so another error
// whose text ends the same way names no mod. The game names neither the
// mod that needs it nor the mod that added it.
var removedByRE = regexp.MustCompile(`^Error in assignID: .* with name '[^']*' does not exist\. It was removed by ([A-Za-z0-9][A-Za-z0-9 ._-]*?)\.?$`)

// notWorldMods are the paths in a log that are never the world's mod at
// fault: the game's own data and Foreman's helper mod.
var notWorldMods = []string{"core", "base", modsettingsmod.ModName}

// RunFailureReason reads a failed one-off game run (the map preview, the
// resource count, territories, chart, planets and mod settings runs, SPEC
// 5.6 and 9.6) the way a failed start reads the game's log (SPEC 8.7), so a
// page can word both alike: the catalogue's Kind or "", the mod or mods the
// lines name, and Said, the game's error line. It is the only reader of a
// failed run's mod, so every page names the same one (see runFailureMod).
// Everything is masked with
// secrets and any printed secret command, then cut, as a start's reason is
// (SPEC 14.8). ok is false when err is not a run the game failed, out of
// memory included, which keeps its own wording.
//
// Everything here is what the game's output says, and a mod's own code can
// print lines that look like the game's error (SPEC 14.1, 14.6). A name
// that matches one of the world's installed mods means that mod exists, not
// that it is at fault, so a page words the reason as what the game
// reported, and escapes Said.
func RunFailureReason(err error, secrets ...secret.Secret) (r LoadReason, ok bool) {
	pe := gameFailure(err)
	if pe == nil {
		return LoadReason{}, false
	}
	var f loadFailure
	if pe.ErrorLine != "" {
		f.add(pe.ErrorLine)
	}
	for _, b := range pe.Bullets {
		f.add(b)
	}
	redact := func(s string) string { return Redact(maskSecretCommand(s), secrets...) }
	r = f.reason(redact)
	if r.Kind == crashreasons.ModError {
		if name := runFailureMod(pe); name != "" {
			r.Mod = shownName(name, redact)
		}
	}
	return r, true
}

// runFailureMod is the name of the mod a failed run's mod error names, when
// its lines give the name rather than only the title (SPEC 5.6, 8.7): the
// mod of the event line next to a control-stage error; else the mod whose
// load failed; else the first path into a mod in the error line. The game's
// own data and Foreman's helper are never it. A traceback lists the frames
// that led there, library mods among them, so it never names the mod. ""
// leaves the mod as the start's reading of the error line gives it: a
// control-stage error's title.
func runFailureMod(pe *PreviewError) string {
	worlds := func(name string) bool { return !slices.Contains(notWorldMods, name) }
	if m := eventLineRE.FindStringSubmatch(pe.EventLine); m != nil && worlds(m[1]) {
		return m[1]
	}
	if m := modLoadFailed.FindStringSubmatch(pe.ErrorLine); m != nil && worlds(m[1]) {
		return m[1]
	}
	for _, m := range modPathRE.FindAllStringSubmatch(pe.ErrorLine, -1) {
		if worlds(m[1]) {
			return m[1]
		}
	}
	return ""
}

// gameFailure is err's failed run, or nil when err is not a run the game
// failed: no run's error, or out of memory.
func gameFailure(err error) *PreviewError {
	var pe *PreviewError
	if !errors.As(err, &pe) || pe.OOM {
		return nil
	}
	return pe
}
