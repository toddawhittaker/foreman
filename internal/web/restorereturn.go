package web

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/world"
)

// A restore or rollback that ends at once returns to the page it was begun
// on, and a toast there says what was done, with a link to the world's
// snapshots for the details (SPEC 6.5, 17.9). The page carries where to go
// in its address as returnField, which only returnPath's local paths pass
// (SPEC 14.17), so it is never an open redirect.

// Parameters that carry a restore's result to the page it returns to.
const (
	restoredWorldQuery = "restored-world"
	restoredSnapQuery  = "restored-snap"
	restoredUndoQuery  = "restored-undo"
)

var dropRestored = []string{restoredWorldQuery, restoredSnapQuery, restoredUndoQuery}

// withReturn adds ret, the page to come back to, to the address path of a
// confirmation page; with no ret it is path as it is.
func withReturn(path, ret string) string {
	if ret == "" {
		return path
	}
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return path + sep + returnField + "=" + url.QueryEscape(ret)
}

// returnOf is the page r's address says to come back to, or "" when it names
// none or one that is not Foreman's own.
func returnOf(r *http.Request) string { return returnPath(r.URL.Query().Get(returnField)) }

// restoredURL is ret, a page returnPath allowed, carrying the restore of
// snapshot snap of world id, and undo, the snapshot taken first ("" when
// none was), for its toast. A result already in ret is replaced.
func restoredURL(ret, id, snap, undo string) string {
	result := url.Values{restoredWorldQuery: {id}, restoredSnapQuery: {snap}}
	if undo != "" {
		result.Set(restoredUndoQuery, undo)
	}
	return withResult(ret, dropRestored, result)
}

// withResult is ret, a page returnPath allowed, with the parameters in drop
// replaced by result, which carries an action's result for its toast.
func withResult(ret string, drop []string, result url.Values) string {
	u, err := url.Parse(ret)
	if err != nil {
		return ret
	}
	q := u.Query()
	for _, k := range drop {
		q.Del(k)
	}
	for k, v := range result {
		q[k] = v
	}
	u.RawQuery, u.Fragment = q.Encode(), ""
	return u.String()
}

// restoredFacts reads the world and snapshot r's address says were just
// restored. ok is false unless both exist, so a crafted link names only real
// ones; it can still claim a restore that was not done, which misleads only
// whoever opens that link (the text is escaped and the link is Foreman's
// own).
func (s *server) restoredFacts(r *http.Request) (sum world.Summary, snap world.Snapshot, ok bool) {
	q := r.URL.Query()
	id, name := q.Get(restoredWorldQuery), q.Get(restoredSnapQuery)
	if !world.ValidID(id) || !world.ValidSnapshotName(name) {
		return world.Summary{}, world.Snapshot{}, false
	}
	snap, err := s.worlds.Snapshot(id, name)
	if err != nil {
		return world.Summary{}, world.Snapshot{}, false
	}
	sum, err = s.worlds.Get(r.Context(), id)
	if err != nil {
		return world.Summary{}, world.Snapshot{}, false
	}
	return sum, snap, true
}

// restoredToast says a restore was done, on the page it returned to, with a
// link to the world's Snapshots page, which names the snapshot that undoes
// it. It is nil unless r names a world and snapshot that exist.
func (s *server) restoredToast(r *http.Request) []Toast {
	sum, snap, ok := s.restoredFacts(r)
	if !ok {
		return nil
	}
	id, name := sum.ID, snap.Name
	details := snapshotsPath(id) + "?" + url.Values{"restored": {name}}.Encode()
	if undo := r.URL.Query().Get(restoredUndoQuery); world.ValidSnapshotName(undo) {
		if _, err := s.worlds.Snapshot(id, undo); err == nil {
			details = snapshotsPath(id) + "?" + url.Values{"undo": {undo}}.Encode()
		}
	}
	link := i18n.LinkMsg{Href: details, Text: i18n.M("worlds.restore.returned.link")}
	return []Toast{{Text: i18n.M("worlds.restore.returned", "world", sum.Name, "label", snapshotLabelArg(snap), "link", link), Drop: dropRestored}}
}
