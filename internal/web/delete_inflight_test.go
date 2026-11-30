package web

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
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

// The Delete page and delete_world's preview refuse while an action runs on
// the world, as the delete itself does, so neither offers what is then
// refused (SPEC 5.10, 21.8).
func TestDeletePageAndMCPPreviewRefuseWhileAnActionRuns(t *testing.T) {
	r := newWorldsRig(t)
	_, id := r.seedTwo()
	runs := r.h.(*Handler).runs
	release := make(chan struct{})
	if !runs.runOn([]string{id}, false, func(context.Context) actionResult {
		<-release
		return actionResult{}
	}) {
		t.Fatal("the action did not start")
	}
	t.Cleanup(func() { close(release) })

	body := r.get(deletePath(id), withCookie(r.cookie)).Body.String()
	if !strings.Contains(body, "cannot be deleted until it ends") || strings.Contains(body, `name="confirm_name"`) {
		t.Errorf("the Delete page offers a delete while an action runs:\n%s", body)
	}
	res, _ := call(t, r.cs, "delete_world", map[string]any{"world_id": id})
	if !res.IsError || !strings.Contains(resultText(res), "cannot be deleted until it ends") {
		t.Errorf("the preview did not refuse: %s", resultText(res))
	}
}
