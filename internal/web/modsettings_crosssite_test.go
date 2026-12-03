package web

import (
	"context"
	"html"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/toddawhittaker/foreman/internal/game"
)

// SPEC 14.3, 14.7: reading the mod settings form can start a game run, so
// another site's page may not make a signed-in browser open the editor or
// its form part, nor step 3 of the guided Generate. The refusal starts no
// run and offers this site's own link to try again, which does.
func TestModSettingsRefuseAnotherSite(t *testing.T) {
	g := newModsRig(t, false)
	id := g.world20("Base", "fmtest_1.0.0")
	flow := g.flowWorld()
	defs := fmtestSettingDefs(t)
	var runs atomic.Int32
	old := modSettingDefs
	modSettingDefs = func(*game.Controller, context.Context, string) (*game.ModSettingDefs, error) {
		runs.Add(1)
		return defs, nil
	}
	t.Cleanup(func() { modSettingDefs = old })
	g.writeSettingsFile(id, gameFile(t, "2.0.77"))
	g.writeSettingsFile(flow, gameFile(t, "2.0.77"))

	paths := []string{
		modSettingsEditPath(id), modSettingsEditPath(id) + "?wait=1", modSettingsEditPath(id) + "/form",
		flowModSettingsPath(flow), flowModSettingsPath(flow) + "?wait=1", flowModSettingsPath(flow) + "/form",
	}
	for _, p := range paths {
		for _, site := range []string{"cross-site", "same-site"} {
			rep := g.do(http.MethodGet, p, nil, http.Header{"Cookie": {g.cookie.String()}, "Sec-Fetch-Site": {site}})
			if rep.StatusCode != http.StatusForbidden {
				t.Errorf("%s from %s: %d, want 403", p, site, rep.StatusCode)
			}
			if !strings.Contains(html.UnescapeString(rep.body), `href="`+p+`"`) {
				t.Errorf("%s from %s offers no link to try again:\n%s", p, site, rep.body)
			}
		}
	}
	if n := runs.Load(); n != 0 {
		t.Fatalf("requests from another site read the definitions %d times", n)
	}
	rep := g.do(http.MethodGet, modSettingsEditPath(id)+"/form", nil, http.Header{"Cookie": {g.cookie.String()}, "Sec-Fetch-Site": {"same-origin"}})
	if rep.StatusCode != http.StatusOK || runs.Load() != 1 {
		t.Errorf("this site's own request: %d, %d runs", rep.StatusCode, runs.Load())
	}
}
