package web

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

// SPEC 5.10, 5.2: an action that holds no world lock, such as an import,
// may still store its result under the world's id. Delete refuses while one
// runs, so the result never lands under an id a new world may get.
func TestDeleteRefusedWhileAnUnlockedActionRuns(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	_, id := hn.seedTwo()
	runs := hn.h.(*Handler).runs
	release := make(chan struct{})
	if !runs.runOn([]string{id}, false, func(context.Context) actionResult {
		<-release
		return actionResult{}
	}) {
		t.Fatal("the action did not start")
	}
	t.Cleanup(func() { close(release) })

	rec := hn.post(deletePath(id), url.Values{"confirm_name": {"Second"}}, withCookie(c))
	if rec.Code == http.StatusSeeOther {
		t.Fatalf("delete went ahead while an action ran: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if _, err := os.Stat(filepath.Join(hn.worlds.Dirs().Worlds, id)); err != nil {
		t.Errorf("the world folder went: %v", err)
	}
}
