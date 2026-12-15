package game

import (
	"errors"
	"regexp"
	"slices"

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
// another still needs it, which names the mod that removed it: "<type> with
// name '<prototype>' does not exist. It was removed by <mod>." The game
// names neither the mod that needs it nor the mod that added it.
var removedByRE = regexp.MustCompile(`with name '[^']*' does not exist\. It was removed by ([A-Za-z0-9][A-Za-z0-9 ._-]*?)\.?$`)

// notWorldMods are the paths in a log that are never the world's mod at
// fault: the game's own data and Foreman's helper mod.
var notWorldMods = []string{"core", "base", modsettingsmod.ModName}

// CrashedMod is the name of the mod the game's error names, for a run that
// failed in the game (SPEC 5.6, 8.7): in a control-stage error, the mod of
// the event line next to the error line; otherwise the first path into a
// mod in the game's first error line; otherwise, in a data-stage error, the
// mod that removed a prototype another needs, or the mod whose own error the
// line gives. A traceback lists the frames that led
// there, library mods among them, so it never names the mod. The name is
// empty when the error is not a game failure or names no mod of the world. A
// name is what the log says: the caller checks it is one of the world's mods
// before it shows it.
func CrashedMod(err error) string {
	pe := gameFailure(err)
	if pe == nil {
		return ""
	}
	if m := eventLineRE.FindStringSubmatch(pe.EventLine); m != nil && !slices.Contains(notWorldMods, m[1]) {
		return m[1]
	}
	for _, m := range modPathRE.FindAllStringSubmatch(pe.ErrorLine, -1) {
		if !slices.Contains(notWorldMods, m[1]) {
			return m[1]
		}
	}
	// A mod's own data-stage error names that mod first, as the start path
	// reads it, so its text cannot name another mod as the remover. Only a
	// message with the mod's own text after the colon counts: one whose
	// reason is on the lines under it may be a missing dependency, whose fix
	// is to install it, not to remove the mod that needs it.
	if m := modLoadFailed.FindStringSubmatch(pe.ErrorLine); m != nil && m[2] != "" && !slices.Contains(notWorldMods, m[1]) {
		return m[1]
	}
	if m := removedByRE.FindStringSubmatch(pe.ErrorLine); m != nil && !slices.Contains(notWorldMods, m[1]) {
		return m[1]
	}
	return ""
}

// CrashedModTitle is the title and version a control-stage error line names
// its mod by, "The mod <title> (<version>) caused a non-recoverable error",
// for the caller to match to one of the world's mods when CrashedMod names
// none (SPEC 5.6, 8.7). Both are empty when the error is not a game failure
// or its line has another form.
func CrashedModTitle(err error) (title, version string) {
	pe := gameFailure(err)
	if pe == nil {
		return "", ""
	}
	if m := nonRecoverableRE.FindStringSubmatch(pe.ErrorLine); m != nil {
		return m[1], m[2]
	}
	return "", ""
}

// RunFailureReason reads a failed one-off game run (the map preview, the
// resource count, territories, chart, planets and mod settings runs, SPEC
// 5.6 and 9.6) the way a failed start reads the game's log (SPEC 8.7), so a
// page can word both alike: the catalogue's Kind or "", the mod or mods the
// lines name, and Said, the game's error line. Everything is masked with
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
	return f.reason(func(s string) string { return Redact(maskSecretCommand(s), secrets...) }), true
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
