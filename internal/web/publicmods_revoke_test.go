package web

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// SPEC 9.16, 14.18: turning the page off ends a stranger's hold on the
// download places. Downloads in progress on both routes, each with a
// writer blocked on a reader that stopped, end when an admin switches the
// page off through the normal setting, new requests get 404, and the
// places are free again once the page is back on.
func TestTurningThePageOffEndsDownloadsInProgress(t *testing.T) {
	p := newPublicRig(t)
	full := bigModZip(t, "big", "1.0.0", 8<<20)
	if err := os.WriteFile(filepath.Join(p.modsDir(p.id), "big_1.0.0.zip"), full, 0o600); err != nil {
		t.Fatal(err)
	}
	file, all := PublicModFilePath(p.id, "big_1.0.0.zip"), PublicModsAllPath(p.id)
	var held []*http.Response
	defer func() {
		for _, r := range held {
			_ = r.Body.Close()
		}
	}()
	for _, path := range []string{file, all, file, all} {
		resp, err := http.Get(p.url + path) //nolint:gosec,noctx,bodyclose // the test's own server
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, resp) //nolint:bodyclose // closed by the deferred loop; the body is left unread so the write blocks
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d", path, resp.StatusCode)
		}
	}
	waitFor(t, func() bool { return p.anon(file).StatusCode == http.StatusServiceUnavailable })

	if rep := p.post(PathPublicModsSettings, url.Values{"public_mods": {PublicModsOff}}); rep.StatusCode != http.StatusSeeOther {
		t.Fatalf("switching off: %d", rep.StatusCode)
	}
	for i, resp := range held {
		got := make(chan error, 1)
		go func() {
			b, err := io.ReadAll(resp.Body)
			if err == nil && len(b) >= len(full) {
				err = io.ErrNoProgress // marks a whole download
			} else if err == nil {
				err = io.ErrUnexpectedEOF
			}
			got <- err
		}()
		select {
		case err := <-got:
			if errors.Is(err, io.ErrNoProgress) {
				t.Errorf("download %d ran to the end after the page was turned off", i+1)
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("download %d still runs after the page was turned off", i+1)
		}
	}
	for _, path := range []string{file, all, PathPublicMods} {
		if rep := p.anon(path); rep.StatusCode != http.StatusNotFound {
			t.Errorf("%s while off: %d, want 404", path, rep.StatusCode)
		}
	}

	// Every place came back.
	p.setting(true)
	for _, path := range []string{file, all, file, all} {
		resp, err := http.Get(p.url + path) //nolint:gosec,noctx,bodyclose // the test's own server
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, resp) //nolint:bodyclose // closed by the deferred loop
		if resp.StatusCode != http.StatusOK {
			t.Errorf("%s after the page came back: %d, want 200", path, resp.StatusCode)
		}
	}
}
