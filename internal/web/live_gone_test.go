package web

import (
	"bufio"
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
)

// folderChecks lets a test make the live streams' check for their world's
// folder find it missing, without moving it. Call it before the rig, so the
// check is put back after the rig's streams end.
type folderChecks struct {
	mu      sync.Mutex
	misses  int  // the next checks that find the folder missing
	missing bool // every check finds it missing
	n       int  // the checks made
}

func fakeFolderChecks(t *testing.T) *folderChecks {
	t.Helper()
	c := &folderChecks{}
	old := streamFolderThere
	streamFolderThere = func(s *server, id string) error {
		c.mu.Lock()
		c.n++
		miss := c.missing || c.misses > 0
		if c.misses > 0 {
			c.misses--
		}
		c.mu.Unlock()
		if miss {
			return &fs.PathError{Op: "openat", Path: id, Err: fs.ErrNotExist}
		}
		return old(s, id)
	}
	t.Cleanup(func() { streamFolderThere = old })
	return c
}

func (c *folderChecks) set(misses int, missing bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.misses, c.missing = misses, missing
}

// waitChecks waits until n more checks have been made after those already
// counted.
func (c *folderChecks) waitChecks(t *testing.T, n int) {
	t.Helper()
	c.mu.Lock()
	want := c.n + n
	c.mu.Unlock()
	deadline := time.Now().Add(10 * time.Second)
	for {
		c.mu.Lock()
		got := c.n
		c.mu.Unlock()
		if got >= want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d folder checks, want %d", got, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func fastHeartbeat(t *testing.T) {
	t.Helper()
	was, again := heartbeatEvery, goneRecheck
	heartbeatEvery, goneRecheck = 20*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { heartbeatEvery, goneRecheck = was, again })
}

// SPEC 6.5, 16.3: a restore puts its world back with two renames, and a
// check between them finds the folder missing for a moment. One miss is
// not a world gone, so the page is never sent away to "No active world"
// while its world is coming back.
func TestLiveStreamIgnoresASingleMiss(t *testing.T) {
	checks := fakeFolderChecks(t)
	fastHeartbeat(t)
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	buf, ended, closeIt := g.collectEvents(id)
	defer closeIt()
	checks.waitChecks(t, 1)
	checks.set(1, false)
	checks.waitChecks(t, 5)
	if strings.Contains(buf.String(), "event: moved") {
		t.Errorf("one miss sent the page away:\n%s", buf.String())
	}
	select {
	case <-ended:
		t.Error("the stream ended after one miss")
	default:
	}
}

// SPEC 6.5, 16.3: while an operation runs on the world, as a restore does
// while it swaps the folder, a missing folder sends nothing, however often
// it is missed. Once the operation ends and the folder is still missing,
// the page loads again.
func TestLiveStreamWaitsForTheOperationBeforeAWorldIsGone(t *testing.T) {
	checks := fakeFolderChecks(t)
	fastHeartbeat(t)
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	g.startGame(id)
	// Someone is online, so the stop counts down, an operation that runs
	// until it is cancelled.
	g.join(id, "alice")
	resp, r := g.eventsAfterRegions(t, id)
	defer func() { _ = resp.Body.Close() }()
	events := make(chan string, 256)
	go func() {
		defer close(events)
		for {
			name, data, err := readEvent(t, r)
			if err != nil {
				return
			}
			events <- name + ": " + data
		}
	}()
	g.wantRedirectHome(g.post(gamePath(id, "stop"), url.Values{"countdown": {"60"}}))
	g.waitOperation(id, game.AuditStop)
	checks.set(0, true)
	checks.waitChecks(t, 6)
	quiet := time.After(300 * time.Millisecond)
	for waiting := true; waiting; {
		select {
		case ev := <-events:
			if strings.HasPrefix(ev, "moved: ") {
				t.Fatalf("a miss during the stop's countdown sent the page away: %s", ev)
			}
		case <-quiet:
			waiting = false
		}
	}
	g.wantRedirectTo(PathServerResult, g.post(gamePath(id, "cancel-stop"), url.Values{}))
	deadline := time.After(10 * time.Second)
	for {
		select {
		case ev, open := <-events:
			if !open {
				t.Fatal("the stream ended with no moved event")
			}
			if strings.HasPrefix(ev, "moved: ") {
				if !strings.Contains(ev, "No active world") {
					t.Errorf("moved event %q, want no active world said", ev)
				}
				return
			}
		case <-deadline:
			t.Fatal("no moved event after the operation ended")
		}
	}
}

// SPEC 16.3, 17.9: a world moved away after its page was drawn but before
// the stream connects, or while it reconnects, still sends the page to
// load again, rather than answer the stream "not found" for as long as
// the browser keeps trying.
func TestLiveStreamOfAWorldGoneBeforeItConnectsLoadsThePageAgain(t *testing.T) {
	fastHeartbeat(t)
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	dir := filepath.Join(g.worlds.Dirs().Worlds, id)
	if err := os.Rename(dir, filepath.Join(t.TempDir(), id)); err != nil {
		t.Fatal(err)
	}
	resp := g.openEvents(id, true)
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the stream answered %d, want 200 and a moved event", resp.StatusCode)
	}
	r := bufio.NewReader(resp.Body)
	if data := eventNamed(t, r, "moved"); !strings.Contains(data, "No active world") {
		t.Errorf("moved event %q, want no active world said", data)
	}
	if _, _, err := readEvent(t, r); err == nil {
		t.Error("the stream went on after its world was gone")
	}
}

// SPEC 14.5: an address that cannot name a world is still not found; only
// a world's own address is told to load again.
func TestLiveStreamOfAnInvalidWorldIsNotFound(t *testing.T) {
	g := newGameRig(t, image21)
	g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	resp := g.openEvents("Not-A-World", true)
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("the stream answered %d, want 404", resp.StatusCode)
	}
}
