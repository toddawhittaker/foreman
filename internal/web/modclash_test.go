package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/modportal"
)

// clashPortal answers the search "clash" with mods that clash with a world
// that has inst and Space Age off, and one that does not.
type clashPortal struct{ ModPortal }

func (p clashPortal) Search(ctx context.Context, line, query string) ([]modportal.Hit, error) {
	if query != "clash" {
		return p.ModPortal.Search(ctx, line, query)
	}
	var hits []modportal.Hit
	for _, n := range []string{"needs-sa", "hates-inst", "hates-fine", "fine"} {
		hits = append(hits, modportal.Hit{Name: n, Title: n, LatestVersion: "1.0.0"})
	}
	return hits, nil
}

func clashRig(t *testing.T) (*modsRig, string) {
	g := newModsRigWrapped(t, true, func(p ModPortal) ModPortal { return clashPortal{p} })
	g.portal.AddZip("needs-sa", "1.0.0", "space-age")
	g.portal.AddZip("hates-inst", "1.0.0", "! inst")
	g.portal.AddZip("hates-fine", "1.0.0", "! fine")
	g.portal.AddZip("fine", "1.0.0")
	return g, g.world20("Base", "inst_1.0.0")
}

// SPEC 9.1: a row whose mod may not run in the world comes with a caution,
// a toggletip naming the mod, that says why and what to do; "+" stays.
func TestSearchRowsCarryTheirClash(t *testing.T) {
	g, id := clashRig(t)
	code, body := g.getStatus(modsPath(id) + "/search?q=clash")
	if code != http.StatusOK {
		t.Fatalf("status %d", code)
	}
	body = squash(plain(body))
	wantIn(t, "search", body,
		`<div class="hit__act" id="mod-needs-sa-act" data-tips>`,
		`aria-controls="mod-needs-sa-clash" aria-describedby="mod-needs-sa-clash"`,
		`may not run here</span></button>`,
		`needs Space Age. Turn Space Age on for this world, or pick another mod.`,
		`cannot run together with inst, which this world has. Remove inst on the review page, or pick another mod.`,
		`<input type="hidden" name="name" value="needs-sa">`)
	for _, n := range []string{"fine", "hates-fine"} {
		if strings.Contains(body, `id="mod-`+n+`-clash"`) {
			t.Errorf("%s has a caution", n)
		}
	}
	// "+" stays for a clashing mod (SPEC 9.2: the review page offers the fix).
	if act := between(body, `id="mod-needs-sa-act"`, `</li>`); !strings.Contains(act, `<input type="hidden" name="op" value="add">`) {
		t.Errorf("no add button: %s", act)
	}
}

// The caution is worked out again with each redraw: picking fine makes
// hates-fine clash with the plan, and the others keep theirs.
func TestSearchRowClashSurvivesTheRedraw(t *testing.T) {
	g, id := clashRig(t)
	rows := url.Values{"name": {"fine"}, "op": {"add"}, "row": {"needs-sa", "hates-inst", "hates-fine", "fine"}}
	rec := g.harness.post(planModsPath(id), rows, withCookie(g.cookie), withHeader("HX-Request", "true"))
	if rec.Code != http.StatusOK {
		t.Fatalf("add: %d", rec.Code)
	}
	body := squash(plain(rec.Body.String()))
	wantIn(t, "redraw", body,
		`id="mod-needs-sa-act" hx-swap-oob="true" data-tips>`, `id="mod-needs-sa-clash"`,
		`id="mod-hates-inst-act" hx-swap-oob="true" data-tips>`,
		`id="mod-hates-fine-act" hx-swap-oob="true" data-tips>`,
		`cannot run together with`, `which is in the plan. Take one of them out of the plan.`,
		`id="mod-fine-act" hx-swap-oob="true">`)
}

// A slow portal leaves the cautions out rather than holding the rows.
func TestSearchRowClashHasADeadline(t *testing.T) {
	g, id := clashRig(t)
	was := clashWait
	clashWait = 20 * time.Millisecond
	t.Cleanup(func() { clashWait = was })
	g.portal.FullDelay = time.Second
	start := time.Now()
	code, body := g.getStatus(modsPath(id) + "/search?q=clash")
	if code != http.StatusOK || strings.Contains(body, "-clash\"") {
		t.Fatalf("status %d, caution shown", code)
	}
	if d := time.Since(start); d > 900*time.Millisecond {
		t.Errorf("the search took %v", d)
	}
}
