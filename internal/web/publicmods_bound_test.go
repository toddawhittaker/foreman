package web

import (
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 14.18, 14.1: a stranger's requests cannot make Foreman read the
// mods folder without bound. While the four download places are held, a
// download of any name, found or not, is refused before the folder is
// read; and page views that arrive together share one read.
func TestPublicRequestsBoundTheModsFolderReads(t *testing.T) {
	p := newPublicRig(t, "alpha_1.0.0")
	if err := os.WriteFile(filepath.Join(p.modsDir(p.id), "big_1.0.0.zip"), bigModZip(t, "big", "1.0.0", 8<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	big := PublicModFilePath(p.id, "big_1.0.0.zip")
	var held []*http.Response
	defer func() {
		for _, r := range held {
			_ = r.Body.Close()
		}
	}()
	for range maxPublicDownloads {
		resp, err := http.Get(p.url + big) //nolint:gosec,noctx,bodyclose // the test's own server
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, resp) //nolint:bodyclose // closed by the deferred loop; the body is left unread so the write blocks
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("held download: %d", resp.StatusCode)
		}
	}

	var builds, joins atomic.Int64
	var blocking atomic.Bool
	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	t.Cleanup(world.SetModShareHookForTest(func(event string) {
		switch event {
		case "build":
			builds.Add(1)
			if blocking.Load() {
				<-release
			}
		case "join":
			joins.Add(1)
		}
	}))

	// Downloads while the places are held: refused before any read.
	var wg sync.WaitGroup
	for i := range 20 {
		path := big
		switch i % 3 {
		case 1:
			path = PublicModFilePath(p.id, "missing_1.0.0.zip")
		case 2:
			path = PublicModsAllPath(p.id)
		}
		wg.Go(func() {
			if rep := p.anon(path); rep.StatusCode != http.StatusServiceUnavailable {
				t.Errorf("%s while the places are held: %d, want 503", path, rep.StatusCode)
			}
		})
	}
	wg.Wait()
	if n := builds.Load(); n != 0 {
		t.Fatalf("%d reads of the mods folder for refused downloads, want 0", n)
	}

	// Page views that arrive together: one read, the rest wait for it.
	const views = 8
	blocking.Store(true)
	for range views {
		wg.Go(func() {
			if rep := p.anon(PathPublicMods); rep.StatusCode != http.StatusOK {
				t.Errorf("page: %d", rep.StatusCode)
			}
		})
	}
	waitFor(t, func() bool { return builds.Load() == 1 && joins.Load() == views-1 })
	once.Do(func() { close(release) })
	wg.Wait()
	if n := builds.Load(); n != 1 {
		t.Errorf("%d reads for %d page views at once, want 1", n, views)
	}
}
