package web

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/world"
)

// A snapshot selection is a rule, such as "every automatic snapshot", plus
// the boxes ticked by hand and the boxes the rule ticked that were unticked.
// "Select all automatic" posts the rule rather than one name per snapshot,
// so a selection of thousands fits the form size limit (SPEC 6.12). Its post
// is kept in memory under a token and answers with a redirect to the list,
// at an address that names it, so a reload never asks to send the form
// again, and no address carries the list (SPEC 17.17).
const (
	// fieldRule carries the rule the list was drawn with, fieldSkip each
	// box the rule covers that was unticked, and fieldFingerprint the
	// fingerprint of the snapshots the confirmation counted under the rule.
	fieldRule        = "rule"
	fieldSkip        = "skip"
	fieldFingerprint = "fingerprint"
	// fieldSel names a kept selection in an address.
	fieldSel = "sel"

	selectionTTL            = 2 * time.Hour
	maxSelectionsPerUser    = 8
	maxSelections           = 64
	selectionWorldSeparator = ":"
)

// selection is what a person ticked on a snapshot list.
type selection struct {
	// refs are the snapshots ticked by hand.
	refs []world.SnapshotRef
	// rule is "automatic" for every world's automatic snapshots,
	// "automatic:<world id>" for one world's, or empty.
	rule string
	// skips are snapshots the rule covers that were unticked.
	skips []world.SnapshotRef
	// fingerprint names the set the confirmation counted under the rule. A
	// snapshot's time is when it began, not when it was listed, so a time
	// limit could let in one that landed later; a fingerprint cannot.
	fingerprint string
	// pressed is true when the shortcut button was just pressed.
	pressed bool
}

func validRule(v string) bool {
	if v == selectAutomatic {
		return true
	}
	id, ok := strings.CutPrefix(v, selectAutomatic+selectionWorldSeparator)
	return ok && world.ValidID(id)
}

func readRefs(values []string) []world.SnapshotRef {
	var out []world.SnapshotRef
	for _, v := range values {
		if ref, ok := parseRef(v); ok && !slices.Contains(out, ref) {
			out = append(out, ref)
		}
	}
	return out
}

// readSelection reads a posted selection, leaving out repeats and values
// that name no snapshot. A shortcut button pressed sets the rule and ticks
// every snapshot it covers again.
func readSelection(r *http.Request) selection {
	_ = r.ParseForm() // a bad form leaves what parsed, which is all a selection needs
	sel := selection{refs: readRefs(r.PostForm[fieldSnap])}
	if v := r.PostForm.Get(fieldSelect); v != "" {
		sel.pressed = true
		if validRule(v) {
			sel.rule = v
		}
		return sel
	}
	if v := r.PostForm.Get(fieldRule); validRule(v) {
		sel.rule = v
		sel.skips = readRefs(r.PostForm[fieldSkip])
		sel.fingerprint = r.PostForm.Get(fieldFingerprint)
	}
	return sel
}

// within narrows an every-world rule to one world, for a world's page.
func (sel selection) within(id string) selection {
	if sel.rule == selectAutomatic {
		sel.rule = selectAutomatic + selectionWorldSeparator + id
	}
	return sel
}

func (sel selection) empty() bool { return len(sel.refs) == 0 && sel.rule == "" }

// covers reports whether the rule takes in a snapshot. It never takes a
// manual or "Before delete" snapshot; only a hand tick does.
func (sel selection) covers(id string, s world.Snapshot) bool {
	return s.Automatic() && (sel.rule == selectAutomatic || sel.rule == selectAutomatic+selectionWorldSeparator+id)
}

// ruleSet lists the snapshots the rule selects now, less its exceptions.
func (sel selection) ruleSet(count *world.SnapshotCount) []world.SnapshotRef {
	var out []world.SnapshotRef
	for _, u := range count.Snapshots() {
		ref := world.SnapshotRef{WorldID: u.WorldID, Name: u.Name}
		if sel.covers(u.WorldID, u.Snapshot) && !slices.Contains(sel.skips, ref) {
			out = append(out, ref)
		}
	}
	return out
}

// fingerprint is a short hash of a set of snapshots, whatever their order.
func fingerprint(refs []world.SnapshotRef) string {
	vals := make([]string, 0, len(refs))
	for _, ref := range refs {
		vals = append(vals, refValue(ref.WorldID, ref.Name))
	}
	slices.Sort(vals)
	sum := sha256.Sum256([]byte(strings.Join(vals, "\n")))
	return hex.EncodeToString(sum[:16])
}

// ticks reports whether a snapshot's box is ticked.
func (sel selection) ticks(id string, s world.Snapshot) bool {
	ref := world.SnapshotRef{WorldID: id, Name: s.Name}
	if slices.Contains(sel.refs, ref) {
		return true
	}
	return sel.covers(id, s) && !slices.Contains(sel.skips, ref)
}

// resolve lists the snapshots the selection names now, in the lists'
// order, then the hand-ticked ones that are gone.
func (sel selection) resolve(count *world.SnapshotCount) []world.SnapshotRef {
	var out []world.SnapshotRef
	for _, u := range count.Snapshots() {
		if sel.ticks(u.WorldID, u.Snapshot) {
			out = append(out, world.SnapshotRef{WorldID: u.WorldID, Name: u.Name})
		}
	}
	for _, ref := range sel.refs {
		if !slices.Contains(out, ref) {
			out = append(out, ref)
		}
	}
	return out
}

// tickNote tells what a shortcut button just ticked, so the reload that
// follows it is not silent. n is the automatic snapshots now ticked. When
// it ticked none, tickToast says so instead.
func (sel selection) tickNote(n int) i18n.Msg {
	if !sel.pressed || n == 0 {
		return i18n.Msg{}
	}
	return i18n.M("worlds.snapshots.tick.some", "count", n)
}

// tickToast is the toast for a shortcut button that found nothing to tick:
// it takes no room, so nothing on the page moves (DESIGN 6, "Toasts").
func (sel selection) tickToast(n int) []Toast {
	if !sel.pressed || n != 0 {
		return nil
	}
	return []Toast{{Text: i18n.M("worlds.snapshots.tick.none")}}
}

// keptSelection is one selection kept under a token for one user.
type keptSelection struct {
	user    int64
	sel     selection
	expires time.Time
}

// selectionStore keeps posted selections, bounded like the mods review's
// drafts: a few per user, a cap in all, and an expiry; the oldest goes
// first. Each holds at most one posted form's worth of names.
type selectionStore struct {
	mu    sync.Mutex
	now   func() time.Time
	byKey map[string]*keptSelection
	order []string // tokens, oldest first
}

func newSelectionStore(now func() time.Time) *selectionStore {
	return &selectionStore{now: now, byKey: map[string]*keptSelection{}}
}

// keep stores k for the user under a new token and returns the token.
func (st *selectionStore) keep(user int64, k keptSelection) string {
	k.user = user
	k.expires = st.now().Add(selectionTTL)
	st.mu.Lock()
	defer st.mu.Unlock()
	st.sweepLocked()
	mine := 0
	for _, t := range st.order {
		if st.byKey[t].user == user {
			mine++
		}
	}
	for i := 0; mine >= maxSelectionsPerUser && i < len(st.order); {
		if t := st.order[i]; st.byKey[t].user == user {
			st.dropLocked(t)
			mine--
			continue
		}
		i++
	}
	for len(st.order) >= maxSelections {
		st.dropLocked(st.order[0])
	}
	token := newToken()
	st.byKey[token] = &k
	st.order = append(st.order, token)
	return token
}

// get returns the selection under token when it is the user's and has not
// expired.
func (st *selectionStore) get(token string, user int64) (keptSelection, bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.sweepLocked()
	k, ok := st.byKey[token]
	if !ok || k.user != user {
		return keptSelection{}, false
	}
	return *k, true
}

func (st *selectionStore) sweepLocked() {
	now := st.now()
	for _, t := range slices.Clone(st.order) {
		if !now.Before(st.byKey[t].expires) {
			st.dropLocked(t)
		}
	}
}

func (st *selectionStore) dropLocked(token string) {
	delete(st.byKey, token)
	st.order = slices.DeleteFunc(st.order, func(t string) bool { return t == token })
}

// selectionPath is path with the kept selection's token.
func selectionPath(path, token string) string { return path + "?" + fieldSel + "=" + token }

// keptFor reads the selection the address names for the user; the zero
// selection when it names none, or one that has expired.
func (s *server) keptFor(r *http.Request, user int64) (keptSelection, bool) {
	return s.selections.get(r.URL.Query().Get(fieldSel), user)
}
