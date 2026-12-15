package game

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/game/crashreasons"
)

const (
	// loadFailureReadLimit bounds the one-shot log read made after a game
	// stopped while loading, in time and in lines; the newest lines are
	// read, and of those only the newest maxLoadFailureBytes are kept.
	loadFailureReadLimit = 5 * time.Second
	maxLoadFailureLines  = 20000
	maxLoadFailureBytes  = 4 << 20
	// listedMods is how many mod names the message names.
	listedMods = 5
	// maxShownModName and maxErrorLine are the longest mod name and game
	// error line shown, in characters.
	maxShownModName = 100
	maxErrorLine    = 300
	// maxCombiningMarks is how many combining marks in a row a shown name keeps.
	maxCombiningMarks = 2
	// maxRecordedMods, maxRequiredVersions and maxVersionText bound what is
	// kept from one log: names per version, distinct versions, and the
	// length of a version.
	maxRecordedMods     = 1000
	maxRequiredVersions = 16
	maxVersionText      = 32
	// maxKeptText bounds a name or line kept before it is redacted and cut.
	maxKeptText = 4096
)

var (
	// "Error Util.cpp:81: message", after the game's seconds prefix.
	errorLine = regexp.MustCompile(`^Error [A-Za-z]+\.cpp:\d+: (.*)$`)
	// The game's sentence for a mod whose error it cannot recover from,
	// inside the error line that wraps it.
	modFatalSentence = regexp.MustCompile(`The mod .+ \(.+\) caused a non-recoverable error`)
	// A message about one mod the game could not load, which names it by
	// its name. A data-stage error in the mod follows the colon (the second
	// group is not empty); otherwise the message ends there and its reason
	// is on the lines under it.
	modLoadFailed = regexp.MustCompile(`Failed to load mod "([^"]+)":( \S)?`)
	// The reasons under a mod's bullet that such a message leaves to them:
	// another mod it declares it cannot run with, or one it needs that is
	// not there.
	incompatibleWith  = regexp.MustCompile(`^•\s+Incompatible with (.+)$`)
	missingDependency = regexp.MustCompile(`^•\s+Missing required dependency \S`)
	// The game lists a mod it cannot load as a bullet line.
	modBullet = regexp.MustCompile(`^•\s+(\S+)$`)
	// The reason under that bullet.
	incompatibleLine = regexp.MustCompile(`Incompatible Factorio version \(current: ([0-9][0-9.]*), required: ([0-9][0-9.]*)\)`)
)

// loadFailure reads the game's log lines after it stopped while loading,
// and keeps only what the patterns above match, never any other line
// (SPEC 14.8).
type loadFailure struct {
	mod     string // the last mod bullet seen, until its reason
	current string
	// byRequired lists the mods by the version they were made for.
	byRequired map[string][]string
	// errLine is the last error line of the run being read, and lastErr
	// that of the run before it, for when this one has said none yet.
	errLine, lastErr string
	// kind is the catalogue's name for the run being read; an older run's
	// is never shown, so no match means unknown (SPEC 8.7).
	kind string
	// runError is the reason the run being read gave for a failed load.
	runError string
	// errMod is the mod the run being read named in a mod's error or a
	// clash between mods, and prevErrMod that of the run prevKind came from
	// (SPEC 8.7, 8.9). errOther and prevErrOther are the second mod of a
	// clash, when the game names it.
	errMod, prevErrMod     string
	errOther, prevErrOther string
	// errOpen is whether errLine is a message about one mod that ended at
	// its colon, its reason still to come on a line under it.
	errOpen bool
	// failed is whether the newest run to finish loading failed to, and
	// failError the reason that run gave (SPEC 8.7).
	failed    bool
	failError string
	// finished is whether the run being read has said how its load ended:
	// in game, or failed. prevKind is the kind of the newest run before it
	// that said anything: a run that ended without a word, or one Foreman
	// stopped while it loaded, leaves it as it was (see crashReason).
	finished bool
	prevKind string
	// runAt is Docker's time of the line that began the run being read,
	// zero when it is not known; prevAt is that of the run prevKind came
	// from, and modsAt that of the newest run that listed a mod made for
	// another version. They say which runs came after an exit Docker saw
	// (see crashLocked). runWhole is whether the run being read began in a
	// read that reached the log's end after Docker restarted the game.
	runAt, prevAt, modsAt time.Time
	runWhole              bool
}

// loadFailed reports whether the newest run's stop is a failed load
// (SPEC 8.7). The newest run's failed-load error counts even before its
// last line is read, since only that path prints it. Otherwise the newest
// run to finish loading failed, and no run after it named a known crash
// reason: other error lines may not be fatal, so they do not end it.
func (f loadFailure) loadFailed() bool {
	switch {
	// finished with failed set means the newest run's own failed-load line.
	case f.finished:
		return f.failed
	case f.runError != "":
		return true
	}
	return f.failed && f.kind == ""
}

// failDetail is the game's words for the failed load loadFailed reports.
func (f loadFailure) failDetail() string {
	if !f.finished && f.runError != "" {
		return f.runError
	}
	return f.failError
}

// add reads one line whose time Docker did not give.
func (f *loadFailure) add(raw string) { f.addAt(time.Time{}, raw) }

// addAt reads one line Docker stamped at (zero when unknown). A mod's name
// is kept whole, not cut, until it is masked, so a cut cannot leave part of
// a secret; Docker's reader already bounds a line's length.
func (f *loadFailure) addAt(at time.Time, raw string) {
	switch ev := ParseLine(raw); ev.Kind {
	case KindLoadStarted:
		// Every run begins here, so an older run's words are not its reason.
		if f.errLine != "" {
			f.lastErr = f.errLine
		}
		if f.kind != "" || f.finished {
			f.prevKind, f.prevAt, f.prevErrMod, f.prevErrOther = f.kind, f.runAt, f.errMod, f.errOther
		}
		f.errLine, f.runError, f.kind, f.finished, f.errMod, f.errOther, f.errOpen = "", "", "", false, "", "", false
		f.runAt, f.runWhole = at, false
	case KindInGame:
		f.failed, f.failError, f.finished = false, "", true
	case KindLoadError:
		f.runError = ev.Detail
	case KindLoadFailed:
		f.failed, f.failError, f.finished = true, f.runError, true
	}
	line := strings.TrimSpace(secondsPrefix.ReplaceAllString(strings.TrimSuffix(raw, "\r"), ""))
	f.kind = crashreasons.Prefer(f.kind, crashreasons.Line(line))
	if m := modBullet.FindStringSubmatch(line); m != nil {
		f.mod = m[1]
		return
	}
	if m := incompatibleLine.FindStringSubmatch(line); m != nil {
		f.addIncompatible(cut(m[1], maxVersionText), cut(m[2], maxVersionText))
		return
	}
	if m := incompatibleWith.FindStringSubmatch(line); m != nil {
		// The mod the message names declares the named one incompatible.
		if f.errOpen {
			f.errOther = cut(m[1], maxKeptText)
		}
		f.addErrReason(line)
		return
	}
	if missingDependency.MatchString(line) {
		f.addErrReason(line)
		return
	}
	if m := errorLine.FindStringSubmatch(line); m != nil {
		f.errLine, f.errOpen = m[1], false
		// The mod's name and version are the reason; the wrapper around
		// them (the game's source function, a stray quote) is not.
		if s := modFatalSentence.FindString(m[1]); s != "" {
			f.errLine = s
		}
		// The mod named, by title in a control-stage error, by name in a data-stage one (see nonRecoverableRE).
		if fatal := nonRecoverableRE.FindStringSubmatch(m[1]); fatal != nil {
			f.errMod, f.errOther = fatal[1], ""
		} else if load := modLoadFailed.FindStringSubmatch(m[1]); load != nil {
			f.errMod, f.errOther, f.errOpen = load[1], "", load[2] == ""
		} else if removed := removedByRE.FindStringSubmatch(m[1]); removed != nil {
			f.errMod, f.errOther = removed[1], ""
		}
	}
}

// addErrReason puts the reason bullet line under the error line, when the
// error line is a message about one mod that ended at its colon, so
// Factorio's words say what went wrong. Under a message about several mods,
// the first reason may not be the one the kind came from, so none is added.
func (f *loadFailure) addErrReason(line string) {
	if !f.errOpen {
		return
	}
	f.errOpen = false
	f.errLine += " " + strings.TrimSpace(strings.TrimPrefix(line, "•"))
}

// addIncompatible records the mod of the last bullet, if any, as made for
// the required version. A mod without a bullet is still counted, once: the
// log holds every run of this start, and the same nameless line from each
// run must not raise the count.
func (f *loadFailure) addIncompatible(current, required string) {
	mod := f.mod
	f.mod = ""
	f.modsAt = f.runAt
	if f.byRequired == nil {
		f.byRequired = map[string][]string{}
	}
	names, known := f.byRequired[required]
	if !known && len(f.byRequired) >= maxRequiredVersions {
		return
	}
	f.current = current
	if len(names) >= maxRecordedMods || slices.Contains(names, mod) {
		return
	}
	f.byRequired[required] = append(names, mod)
}

// reason words why the game stopped, as the end of the start failure's
// message, or returns "" when the log said nothing it may show. redact is
// the page-safe masking of a log line (SPEC 8.6, 14.8); every piece taken
// from the log goes through it before it is cut to length.
func (f *loadFailure) reason(redact func(string) string) LoadReason {
	if len(f.byRequired) > 0 {
		var required string
		for r, names := range f.byRequired {
			if required == "" || len(names) > len(f.byRequired[required]) ||
				(len(names) == len(f.byRequired[required]) && r < required) {
				required = r
			}
		}
		names := f.byRequired[required]
		r := LoadReason{Kind: crashreasons.ModsForOtherVersion, Mods: len(names), Required: redact(required), Current: redact(f.current)}
		r.Shown, r.More = shownNames(names, redact)
		return r
	}
	said := f.errLine
	if said == "" {
		said = f.lastErr
	}
	r := LoadReason{Kind: f.kind}
	if said != "" {
		r.Said = shownText(redact, said)
	}
	r.Mod, r.OtherMod = failedMods(r.Kind, f.errMod, f.errOther, redact)
	return r
}

// failedMods are the mods a mod's error or a clash between mods named, as a
// page may show them, or "" for any other kind: a missing dependency
// outranks both, and its sentence names no mod.
func failedMods(kind, name, other string, redact func(string) string) (string, string) {
	if kind != crashreasons.ModError && kind != crashreasons.ModConflict || name == "" {
		return "", ""
	}
	if kind == crashreasons.ModError || other == "" {
		return shownName(name, redact), ""
	}
	return shownName(name, redact), shownName(other, redact)
}

// crashReason is reason for a crash the monitor found (SPEC 8.7, 8.9). A
// crash is the end of a run before the newest: Docker has started the
// newest again, and Foreman may stop it in a crash loop while it loads. So
// while the newest run has named no reason and not said how its load
// ended, the kind is that of the newest run before it that said anything.
// A run that reached the game, or failed for no known reason, did say, and
// then no older kind is shown. reason itself is for a start, whose newest
// run has ended, so its silence means unknown.
//
// It also returns Docker's time of the line that began the run the kind
// came from (zero when not known), and whether the kind is final. The
// newest run's own kind is. An earlier run's is only when the newest run
// began in a read that reached the log's end after Docker restarted the
// game: every run before it had ended, so their words were all in it.
// Otherwise the follower may not yet have read the words of the run that
// crashed, and the kind is only the last one seen (see flushCrashLocked).
func (f *loadFailure) crashReason(redact func(string) string) (LoadReason, time.Time, bool) {
	r := f.reason(redact)
	switch {
	case len(f.byRequired) > 0:
		return r, f.modsAt, true
	case r.Kind != "" || f.finished:
		return r, f.runAt, true
	}
	r.Kind = f.prevKind
	r.Mod, r.OtherMod = failedMods(f.prevKind, f.prevErrMod, f.prevErrOther, redact)
	return r, f.prevAt, f.runWhole
}

// clone copies f, so lines added to the copy leave f as it was.
func (f *loadFailure) clone() loadFailure {
	c := *f
	c.byRequired = make(map[string][]string, len(f.byRequired))
	for v, names := range f.byRequired {
		c.byRequired[v] = slices.Clone(names)
	}
	return c
}

// shownText is the game's words from its log as a page may show them,
// which a mod's own text can be part of: masked, then without the hidden
// characters (see withoutHidden), then masked again, so a secret is masked
// whether it holds a hidden character or a mod's text splits it with one,
// and last cut to maxErrorLine, so the cut cannot leave part of a secret
// (SPEC 8.6, 14.6, 14.8).
func shownText(redact func(string) string, s string) string {
	return strings.TrimSpace(cut(redact(withoutHidden(redact(s))), maxErrorLine))
}

// LoadReason is the game's own reason it stopped while loading, from its
// log (SPEC 8.7): mods made for another Factorio, or else the game's error
// line, Said. Every piece is masked like a log line. The zero value means
// the log said nothing it may show.
type LoadReason struct {
	// Kind is the crashreasons id for the reason, "" when unknown. Out of
	// memory comes from Docker's OOMKilled flag, never from the log.
	Kind string
	// Mods were made for Factorio Required; the game runs Current. Shown
	// names the first few, and More counts the rest.
	Mods              int
	Required, Current string
	Shown             []string
	More              int
	Said              string
	// Mod names the mod whose error stopped the game, as its error line
	// does: by name, or by title for an error in its script, which a
	// failed one-off run's event line names by name instead. For
	// crashreasons.ModConflict it is the mod that removed what another
	// needs, or the mod that declares another incompatible. It is set only
	// for those two kinds, when the lines name one.
	Mod string
	// OtherMod is the second mod of a crashreasons.ModConflict: the mod
	// Mod declares incompatible. The game names no second mod when one
	// mod removed what another needs, so it is then "".
	OtherMod string
}

// IsZero reports whether the log gave no reason.
func (r LoadReason) IsZero() bool { return r.Mods == 0 && r.Said == "" && r.Kind == "" }

// text is the reason as the end of an English sentence, for the log.
func (r LoadReason) text() string {
	if r.Mods > 0 {
		count := fmt.Sprintf("%d mods were", r.Mods)
		if r.Mods == 1 {
			count = "1 mod was"
		}
		out := fmt.Sprintf(": %s made for Factorio %s, and this game runs %s", count, r.Required, r.Current)
		if len(r.Shown) > 0 {
			out += ": " + strings.Join(r.Shown, ", ")
			if r.More > 0 {
				out += fmt.Sprintf(" and %d more", r.More)
			}
		}
		return out
	}
	if r.Kind == crashreasons.OutOfMemory {
		return ": it ran out of memory"
	}
	if r.Said == "" {
		return ""
	}
	return ". Factorio said: " + r.Said
}

// shownNames is the first listedMods named mods, redacted and cut to
// length, and how many are left out.
func shownNames(names []string, redact func(string) string) ([]string, int) {
	var shown []string
	for _, n := range names {
		if n == "" || len(shown) >= listedMods {
			continue
		}
		shown = append(shown, shownName(n, redact))
	}
	return shown, len(names) - len(shown)
}

// shownName is a mod's name or title from the log as a page may show it
// (SPEC 14.8): the mod's author wrote it. It is masked before and after
// the hidden characters go, as shownText is, and last cut to
// maxShownModName, so a cut cannot leave part of a secret.
func shownName(n string, redact func(string) string) string {
	n = strings.Join(strings.Fields(redact(withoutHidden(redact(n)))), " ")
	if r := []rune(n); len(r) > maxShownModName {
		n = string(r[:maxShownModName]) + "…"
	}
	return n
}

// withoutHidden is text a mod's author may have written, without what could
// hide or disguise it on a page (SPEC 14.6, 14.8): control and format
// characters, bidirectional ones among them, go (they could reorder or hide
// the text around them, and one inside a secret would hide it from the
// mask), tabs and line breaks become spaces, and combining marks past the
// second in a row go, so they cannot draw over nearby text.
func withoutHidden(s string) string {
	marks := 0
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r':
			marks = 0
			return ' '
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
			return -1
		case unicode.Is(unicode.M, r):
			if marks++; marks > maxCombiningMarks {
				return -1
			}
			return r
		}
		marks = 0
		return r
	}, s)
}

// cut keeps at most n characters of s.
func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// stoppedWhileLoading reads the log of the container's run after the game
// stopped while loading and words why (SPEC 7.3, 8.7). The log decides,
// not what the follower has read so far: the container can stop, and
// Docker restart it, before the follower reaches the failure line, and a
// restart's first line begins a new run. Every start makes a fresh
// container (ADR 0003), so its log holds every run of this start, Docker's
// restarts after a crash included, and nothing older. A failed load is
// also marked on the run, as the follower would, so the world's state
// agrees with the error.
func (c *Controller) stoppedWhileLoading(ctx context.Context, w *worldRun, cid string) *StartError {
	f, _ := c.readLoadLog(ctx, cid)
	oom, finished := c.oomKilled(ctx, cid)
	// With events live, the oom event for this exit comes before its die.
	c.awaitDie(ctx, w, cid, finished)
	w.mu.Lock()
	defer w.mu.Unlock()
	reason := f.reason(w.redact)
	// Docker has often restarted the game, and cleared its flag, before
	// this look; noteExit looked when the log ended, before the restart.
	if oom || (w.containerID == cid && w.oomKilled) {
		reason.Kind = crashreasons.OutOfMemory
	}
	if !f.loadFailed() {
		return &StartError{Kind: StartStopped, Reason: reason}
	}
	detail := shownText(w.redact, f.failDetail())
	if w.containerID == cid && !w.run.loadFailed {
		w.run.loadFailed, w.run.inGame, w.run.loadError = true, false, detail
		c.changedLocked(w, true)
	}
	return &StartError{Kind: StartLoadFailed, Detail: detail, Reason: reason}
}

// oomKilled reports whether Docker says the container's last exit was the
// kernel's out-of-memory kill. Docker clears the flag when it restarts the
// container, so a kill it has already restarted reads false. It also gives
// Docker's FinishedAt of that exit, zero when the look failed.
func (c *Controller) oomKilled(ctx context.Context, cid string) (bool, time.Time) {
	ctx, cancel := context.WithTimeout(ctx, loadFailureReadLimit)
	defer cancel()
	cont, err := c.docker.InspectContainer(ctx, cid)
	if err != nil {
		return false, time.Time{}
	}
	return cont.State.OOMKilled, cont.State.FinishedAt
}

// readLoadLog reads the newest lines of the container's log once, within
// the limits above, and keeps the newest of them, so the last run's lines
// are never the ones left out. Each line comes with Docker's time, which
// is kept apart from its text. A read that fails or ends early gives what
// was read before it, and reports false: it may lack the newest lines.
func (c *Controller) readLoadLog(ctx context.Context, cid string) (loadFailure, bool) {
	ctx, cancel := context.WithTimeout(ctx, loadFailureReadLimit)
	defer cancel()
	type line struct {
		at   time.Time
		text string
	}
	var kept []line
	whole := false
	if s, err := c.docker.Logs(ctx, cid, docker.LogOptions{Tail: maxLoadFailureLines, Timestamps: true}); err == nil {
		size := 0
		whole = true
		for range maxLoadFailureLines {
			l, err := s.Next()
			if err != nil {
				whole = errors.Is(err, io.EOF)
				break
			}
			at, text := splitDockerTime(l.Text)
			kept = append(kept, line{at, text})
			size += len(text) + 1
			for size > maxLoadFailureBytes {
				size -= len(kept[0].text) + 1
				kept = kept[1:]
			}
		}
		_ = s.Close()
	}
	var f loadFailure
	for _, l := range kept {
		f.addAt(l.at, l.text)
	}
	return f, whole
}
