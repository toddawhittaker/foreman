package web

import (
	"bufio"
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/world"
)

// streamReads counts the live streams' reads of their worlds, and lets a
// test make the next ones fail with fail. Call it before the rig, so the
// read is put back after the rig's streams end.
type streamReads struct {
	mu   sync.Mutex
	n    map[string]int
	fail error
}

func countStreamReads(t *testing.T) *streamReads {
	t.Helper()
	c := &streamReads{n: map[string]int{}}
	old := streamWorld
	streamWorld = func(s *server, ctx context.Context, id string) (world.Summary, error) {
		c.mu.Lock()
		c.n[id]++
		fail := c.fail
		c.mu.Unlock()
		if fail != nil {
			return world.Summary{}, fail
		}
		return old(s, ctx, id)
	}
	t.Cleanup(func() { streamWorld = old })
	return c
}

func (c *streamReads) of(id string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n[id]
}

func (c *streamReads) failWith(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fail = err
}

// waitReads waits until the world has been read at least n times, then a
// moment more, so a read too many shows.
func (c *streamReads) waitReads(t *testing.T, id string, n int) int {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for c.of(id) < n && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	return c.of(id)
}

// SPEC 7.2, 16.3: a live Server page reads its world's row again once when
// an operation on that world ends, as an update or restore may change what
// it shows. Opening the stream reads it once, and an action on another
// world, which wakes every stream, never reads it.
func TestLiveStreamReadsItsWorldOnlyForItsOwnOperations(t *testing.T) {
	reads := countStreamReads(t)
	g := newUpdateRig(t, &fakeReleases{})
	id := g.newWorld("Base", fixtureNoSA, false)
	other := g.newWorld("Other", fixtureNoSA, false)
	g.addImage(newVersion)
	resp, _ := g.eventsAfterRegions(t, id)
	defer func() { _ = resp.Body.Close() }()
	if n := reads.of(id); n != 0 {
		t.Errorf("opening the stream read the world %d more times", n)
	}
	// An update of a world that is not active runs as an operation on that
	// world, and its stored result wakes every stream.
	g.wantRedirectTo(worldPath(other)+ownResultQuery, g.post(updateURL(other), url.Values{"game_version": {newVersion}}))
	if err := g.waitResult(other, game.AuditUpdate); err != nil {
		t.Fatalf("the update of the other world: %v", err)
	}
	if n := reads.waitReads(t, id, 0); n != 0 {
		t.Errorf("the other world's update read this world %d times, want none", n)
	}
	g.wantRedirectHome(g.post(gamePath(id, "start"), url.Values{}))
	g.waitPage(running)
	if n := reads.waitReads(t, id, 1); n != 1 {
		t.Errorf("the start read the world %d times, want once", n)
	}
	if n := reads.of(other); n != 0 {
		t.Errorf("the other world was read %d times by a stream not on it", n)
	}
}

// SPEC 16.3, 17.9: when the stream's world is gone as it reads it again,
// the page loads afresh, as a page load would, to show what is there now.
func TestLiveStreamOfAWorldGoneLoadsThePageAgain(t *testing.T) {
	reads := countStreamReads(t)
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	resp, r := g.eventsAfterRegions(t, id)
	defer func() { _ = resp.Body.Close() }()
	reads.failWith(&fs.PathError{Op: "open", Path: id, Err: fs.ErrNotExist})
	g.wantRedirectHome(g.post(gamePath(id, "start"), url.Values{}))
	// The world gone was the active one, so the page says none is active
	// rather than name the world that vanished.
	if data := eventNamed(t, r, "moved"); !strings.Contains(data, "No active world") {
		t.Errorf("moved event %q, want no active world said", data)
	}
	if _, _, err := readEvent(t, r); err == nil {
		t.Error("the stream went on after its world was gone")
	}
}

// SPEC 16.3: a fault reading the world again keeps the summary the page
// has, and is logged once for the stream, not at every operation.
func TestLiveStreamKeepsItsWorldWhenTheReadFails(t *testing.T) {
	reads := countStreamReads(t)
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	resp, r := g.eventsAfterRegions(t, id)
	defer func() { _ = resp.Body.Close() }()
	reads.failWith(errors.New("the disk is on fire"))
	g.wantRedirectHome(g.post(gamePath(id, "start"), url.Values{}))
	g.waitPage(running)
	reads.waitReads(t, id, 1)
	g.wantRedirectHome(g.post(gamePath(id, "stop"), url.Values{"countdown": {"0"}}))
	if n := reads.waitReads(t, id, 2); n != 2 {
		t.Fatalf("the world was read %d times, want twice", n)
	}
	// The facts drawn after the stop's failed read, when the stopped game
	// shows the world's own version, not the run's.
	if data := lastEventNamed(t, r, "facts"); !strings.Contains(data, "2.1.24") {
		t.Errorf("facts %q, want the world as the page had it", data)
	}
	if n := strings.Count(g.logs.String(), "the disk is on fire"); n != 1 {
		t.Errorf("the fault is logged %d times, want once:\n%s", n, g.logs.String())
	}
}

// eventNamed reads events until one with the name comes, and returns its
// data, failing the test when none comes within ten seconds.
func eventNamed(t *testing.T, r *bufio.Reader, name string) string {
	t.Helper()
	got := make(chan string, 1)
	go func() {
		for {
			n, data, err := readEvent(t, r)
			if err != nil {
				close(got)
				return
			}
			if n == name {
				got <- data
				return
			}
		}
	}()
	select {
	case data, ok := <-got:
		if !ok {
			t.Fatalf("the stream ended before a %s event", name)
		}
		return data
	case <-time.After(10 * time.Second):
		t.Fatalf("no %s event", name)
	}
	return ""
}

// lastEventNamed reads events until none comes for half a second, and
// returns the data of the last one with the name, failing the test when
// there was none.
func lastEventNamed(t *testing.T, r *bufio.Reader, name string) string {
	t.Helper()
	events := make(chan [2]string)
	go func() {
		defer close(events)
		for {
			n, data, err := readEvent(t, r)
			if err != nil {
				return
			}
			events <- [2]string{n, data}
		}
	}()
	last, seen := "", false
	for {
		select {
		case ev, open := <-events:
			if !open {
				if !seen {
					t.Fatalf("the stream ended with no %s event", name)
				}
				return last
			}
			if ev[0] == name {
				last, seen = ev[1], true
			}
		case <-time.After(500 * time.Millisecond):
			if !seen {
				t.Fatalf("no %s event", name)
			}
			return last
		}
	}
}

// SPEC 7.2, 16.3: an update of a stopped world that ends as the stream
// opens, after it read the world and before it watches the game, still
// shows the new version: the stream never trusts a row read before the
// operation it first sees ended.
func TestLiveStreamOpeningDuringAnUpdateShowsTheNewVersion(t *testing.T) {
	g := newUpdateRig(t, &fakeReleases{})
	id := g.newWorld("Base", fixtureNoSA, false)
	g.addImage(newVersion)
	var once sync.Once
	old := streamOpenRead
	streamOpenRead = func() {
		once.Do(func() {
			g.wantRedirectTo(PathServerResult, g.post(updateURL(id), url.Values{"game_version": {newVersion}}))
			if err := g.waitResult(id, game.AuditUpdate); err != nil {
				t.Errorf("the update: %v", err)
			}
		})
	}
	t.Cleanup(func() { streamOpenRead = old })
	resp := g.openEvents(id, true)
	defer func() { _ = resp.Body.Close() }()
	if data := lastEventNamed(t, bufio.NewReader(resp.Body), "facts"); !strings.Contains(data, "<code>"+newVersion+"</code>") {
		t.Errorf("facts %q, want the version the update set", data)
	}
}

// SPEC 16.3, 17.9: when the active world's folder is moved away while its
// page is open, the stream finds it gone at its next heartbeat and loads
// the page again, saying no world is active, rather than leave controls
// for a world that is not there.
func TestLiveStreamOfAWorldMovedAwayLoadsThePageAgain(t *testing.T) {
	was := heartbeatEvery
	heartbeatEvery = 50 * time.Millisecond
	t.Cleanup(func() { heartbeatEvery = was })
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	resp, r := g.eventsAfterRegions(t, id)
	defer func() { _ = resp.Body.Close() }()
	dir := filepath.Join(g.worlds.Dirs().Worlds, id)
	if err := os.Rename(dir, filepath.Join(t.TempDir(), id)); err != nil {
		t.Fatal(err)
	}
	if data := eventNamed(t, r, "moved"); !strings.Contains(data, "No active world") {
		t.Errorf("moved event %q, want no active world said", data)
	}
}

// SPEC 5.10, 16.3: deleting a world wakes the open streams of its page,
// which load again at once, not at the next heartbeat.
func TestLiveStreamOfADeletedWorldLoadsThePageAgain(t *testing.T) {
	g := newGameRig(t, image21)
	g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	other, err := g.worlds.Create(context.Background(), "Other", "2.1.24", false)
	if err != nil {
		t.Fatal(err)
	}
	resp, r := g.eventsAfterRegions(t, other)
	defer func() { _ = resp.Body.Close() }()
	if rep := g.post(deletePath(other), url.Values{"confirm_name": {"Other"}}); rep.StatusCode != http.StatusSeeOther {
		t.Fatalf("delete answered %d", rep.StatusCode)
	}
	if data := eventNamed(t, r, "moved"); !strings.Contains(data, "Base is now the active world.") {
		t.Errorf("moved event %q, want the active world named", data)
	}
}

// SPEC 7.2, 16.3: a stream looks at every status waiting for an
// operation's end, not only the newest, so an end followed at once by
// another operation's beginning still reads the world again. Operation
// IDs only grow, so an end already seen never counts twice. The updates go
// through takeUpdates, as the stream's own do.
func TestLiveStreamSeesAnEndFollowedByABeginning(t *testing.T) {
	op := func(id uint64, done bool) game.Update {
		return game.Update{Kind: game.UpdateStatus, Status: game.Status{Operation: &game.Operation{ID: id, Done: done}}}
	}
	updates := make(chan game.Update, 4)
	for _, up := range []game.Update{op(7, true), op(8, false), {Kind: game.UpdateLine}} {
		updates <- up
	}
	ends := opEnds{}
	ends.see(op(6, true).Status)
	ended, last := 0, game.Status{}
	changed, open := takeUpdates(op(7, false), updates, func(st game.Status) {
		last = st
		if ends.see(st) {
			ended++
		}
	})
	if !open {
		t.Fatal("takeUpdates saw the updates close")
	}
	if !changed {
		t.Error("the statuses did not wake the page")
	}
	if ended != 1 {
		t.Errorf("%d ends seen, want the one of operation 7", ended)
	}
	if o := last.Operation; o == nil || o.ID != 8 || o.Done {
		t.Errorf("the last status seen is %+v, want operation 8 running", o)
	}
	if len(updates) != 0 {
		t.Errorf("%d updates left waiting", len(updates))
	}
	if ends.see(op(7, true).Status) || ends.see(op(6, true).Status) {
		t.Error("an end already seen, or an older one, counted again")
	}
	close(updates)
	if _, open := takeUpdates(op(9, false), updates, func(game.Status) {}); open {
		t.Error("takeUpdates missed the updates closing")
	}
}
