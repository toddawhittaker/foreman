package web

import (
	"bufio"
	"context"
	"errors"
	"io/fs"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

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
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	other, err := g.worlds.Create(context.Background(), "Other", "2.1.24", false)
	if err != nil {
		t.Fatal(err)
	}
	resp, _ := g.eventsAfterRegions(t, id)
	defer func() { _ = resp.Body.Close() }()
	if n := reads.of(id); n != 0 {
		t.Errorf("opening the stream read the world %d more times", n)
	}
	// A start of a world that is not active is refused, and its result
	// stored, which wakes every stream.
	g.post(gamePath(other, "start"), url.Values{})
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
	if data := eventNamed(t, r, "moved"); !strings.Contains(data, "Base is now the active world.") {
		t.Errorf("moved event %q, want the active world named", data)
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
	if data := eventNamed(t, r, "facts"); !strings.Contains(data, "2.1.24") {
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
