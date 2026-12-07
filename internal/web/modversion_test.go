package web

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/mods"
	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 9.2: an install plan lists each asked mod's releases for the
// world's line, the newest that fits chosen; choosing an older one draws
// the plan again with that release and its own dependencies.
func TestPlanVersionList(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("ver-lib", "1.0.0")
	g.portal.AddZip("ver-lib", "2.0.0")
	g.portal.AddZip("ver-a", "1.0.0", "ver-lib >= 1.0.0")
	g.portal.AddZip("ver-a", "2.0.0", "ver-lib >= 2.0.0")
	g.portal.AddZipFor("1.1", "ver-a", "0.9.0")
	id := g.world20("Base")
	plan := "/worlds/" + id + "/mods/plan"

	code, body := g.getStatus(plan + "?kind=install&name=ver-a")
	if code != http.StatusOK {
		t.Fatalf("status %d\n%s", code, body)
	}
	wantIn(t, "default rows", planRows(body), "ver-a 2.0.0")
	// The list sits in the mod's row, named by its title (issue 620).
	wantIn(t, "default", plain(body), `<label for="mod-ver-a-version" class="visually-hidden">Version of ver-a</label>`,
		`<select id="mod-ver-a-version" name="version-ver-a" hx-post="`+plan+`/redraw" aria-describedby="plan-versions-hint">`,
		`<option value="" selected>Newest that fits (2.0.0)</option>`, `<option value="2.0.0">2.0.0</option>`, `<option value="1.0.0">1.0.0</option>`,
		"Only releases for Factorio 2.0")
	if strings.Contains(body, "0.9.0") {
		t.Error("a release for another game line is listed")
	}

	// Choosing 1.0.0 redraws the plan with it; the library is still the newest that fits.
	rec := g.harness.get(plan+"?kind=install&name=ver-a&version-ver-a=1.0.0", withCookie(g.cookie), withHeader("HX-Request", "true"), withHeader("HX-Target", modPlanID))
	body = rec.Body.String()
	wantIn(t, "chosen rows", planRows(body), "ver-a 1.0.0", "ver-lib 2.0.0")
	wantIn(t, "chosen", plain(body), `<option value="1.0.0" selected>1.0.0</option>`,
		`<option value="">Newest that fits</option>`, "Install 2 mods")

	// Applying it installs exactly the chosen release.
	_, full := g.getStatus(plan + "?kind=install&name=ver-a&version-ver-a=1.0.0")
	v := planValues(t, full)
	v.Set("version-ver-a", "1.0.0")
	g.wantRedirectTo(PathServerResult, g.post(plan, v))
	if err := g.waitResult(id, game.AuditMods); err != nil {
		t.Fatal(err)
	}
	if !g.hasFile(id, "ver-a_1.0.0.zip") || g.hasFile(id, "ver-a_2.0.0.zip") {
		t.Error("the chosen release was not the one installed")
	}
}

// SPEC 9.3: Change version on the installed table holds the mod at its
// version, so nothing changes until another is chosen; an older one goes
// back after a bad update, with a snapshot first (SPEC 9.4).
func TestChangeVersionGoesBack(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("ver-b", "1.0.0")
	g.portal.AddZip("ver-b", "1.1.0")
	id := g.world20("Base", "ver-b_1.1.0")
	plan := "/worlds/" + id + "/mods/plan"

	_, status := g.getStatus(modsPath(id) + "/status")
	link := plan + "?kind=update&amp;name=ver-b&amp;version-ver-b=1.1.0"
	wantIn(t, "status", status, `<span id="`+slotID("version", "ver-b")+`" hx-swap-oob="true"><a href="`+link+`" class="row-menu__item mod-version" hx-get="`+link+`" hx-push-url="true" hx-target="body" hx-select="unset" hx-swap="innerHTML show:window:top" data-plan-link>Change version<span class="visually-hidden"> <span translate="no">ver-b</span></span></a></span>`)

	code, body := g.getStatus(plan + "?kind=update&name=ver-b&version-ver-b=1.1.0")
	if code != http.StatusOK {
		t.Fatalf("status %d\n%s", code, body)
	}
	wantIn(t, "held", plain(body), "Change the version of ver-b in Base?", `<option value="1.1.0" selected>1.1.0 (installed)</option>`,
		`<option value="1.0.0">1.0.0</option>`, `id="plan-same"`, "Nothing changes at this version.", ">Cancel, change nothing</a>")
	for _, gone := range []string{`id="act-apply"`, `id="plan-steps"`, "stay as they are"} {
		if strings.Contains(body, gone) {
			t.Errorf("a plan that changes nothing shows %s", gone)
		}
	}

	code, body = g.getStatus(plan + "?kind=update&name=ver-b&version-ver-b=1.0.0")
	if code != http.StatusOK {
		t.Fatalf("status %d\n%s", code, body)
	}
	wantIn(t, "back rows", planRows(body), "ver-b 1.1.0 to 1.0.0")
	wantIn(t, "back", plain(body), `">Downgrade</dt>`, `id="act-apply"><span data-label>Change 1 mod</span></button>`, "Take a snapshot")
	g.wantRedirectTo(PathServerResult, g.post(plan, withVersions(planValues(t, body), body)))
	if err := g.waitResult(id, game.AuditMods); err != nil {
		t.Fatal(err)
	}
	if !g.hasFile(id, "ver-b_1.0.0.zip") || g.hasFile(id, "ver-b_1.1.0.zip") {
		t.Error("the mod did not go back to 1.0.0")
	}
	if n := g.modSnapshots(id); n != 1 {
		t.Errorf("%d snapshots, want 1", n)
	}
}

var reVersionChosen = regexp.MustCompile(`(?s)<select [^>]*name="(version-[^"]+)"[^>]*>.*?<option value="([^"]*)" selected>`)

// withVersions adds the version lists' chosen values, which are selects,
// not hidden fields.
func withVersions(v url.Values, body string) url.Values {
	for _, m := range reVersionChosen.FindAllStringSubmatch(body, -1) {
		v.Set(m[1], m[2])
	}
	return v
}

// A version is checked on the server against the portal's releases: one
// the portal has not got, or one for another line, is a conflict and is
// never downloaded; one that is not a version at all is refused.
func TestPlanVersionIsChecked(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("ver-c", "1.0.0")
	g.portal.AddZipFor("1.1", "ver-c", "0.5.0")
	id := g.world20("Base")
	plan := "/worlds/" + id + "/mods/plan"

	for _, v := range []string{"9.9.9", "0.5.0"} {
		code, body := g.getStatus(plan + "?kind=install&name=ver-c&version-ver-c=" + v)
		if code != http.StatusConflict {
			t.Fatalf("%s: status %d", v, code)
		}
		wantIn(t, v, plain(body), "The mod portal has no release "+v+" of ver-c for this game version. Choose another version.",
			`<option value="`+v+`" selected>`+v+`</option>`)
		// Posting it anyway, with the page's own form, applies nothing.
		vals := planValues(t, body)
		vals.Set("version-ver-c", v)
		rep := g.post(plan, vals)
		if rep.StatusCode != http.StatusConflict {
			t.Errorf("%s: post status %d", v, rep.StatusCode)
		}
		wantIn(t, v+" post", plain(rep.body), "The mod portal has no release "+v+" of ver-c")
		// The plan is the one the page showed, so only the conflict refuses it.
		if strings.Contains(rep.body, `id="plan-changed"`) {
			t.Errorf("%s: post refused as a changed plan, not by the conflict", v)
		}
	}
	for _, bad := range []string{"../../etc", "1.0", "1.0.0.0", "1.0.99999", "x"} {
		if code, _ := g.getStatus(plan + "?kind=install&name=ver-c&version-ver-c=" + url.QueryEscape(bad)); code != http.StatusBadRequest {
			t.Errorf("%q: status %d, want 400", bad, code)
		}
	}
	if n := g.portal.Downloads("ver-c"); n != 0 {
		t.Errorf("%d downloads", n)
	}
}

// The form keeps a chosen version only for an asked mod of an install or
// update, and the page's draft keeps it.
func TestPlanFormVersions(t *testing.T) {
	f, ok := readPlanForm(url.Values{"kind": {"install"}, "name": {"a", "b"}, "version-a": {"1.2.3"}, "version-z": {"1.0.0"}, "version-b": {""}})
	if !ok {
		t.Fatal("refused")
	}
	if len(f.Versions) != 1 || f.Versions["a"] != "1.2.3" {
		t.Errorf("versions = %v", f.Versions)
	}
	d := newDraftStore(time.Now)
	if got, _ := d.get(d.keep("", 1, "w", f), 1, "w"); got.Versions["a"] != "1.2.3" {
		t.Errorf("draft versions = %v", got.Versions)
	}
	f, ok = readPlanForm(url.Values{"kind": {"disable"}, "name": {"a"}, "version-a": {"nonsense"}})
	if !ok || len(f.Versions) != 0 {
		t.Errorf("disable: ok %v, versions %v", ok, f.Versions)
	}
	p := ModPlanPage{Form: planForm{Kind: mods.KindUpdate, Names: []string{"a"}, Versions: map[string]string{"a": "1.0.0"}}}
	if p.Versions() != nil {
		t.Error("a list without the portal's releases")
	}
}

// Each asked mod's list sits in its own row of the changes, beside its
// title; one hint above the changes serves them all (issue 620, SPEC 9.2).
func TestPlanVersionListShape(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("ver-d", "1.0.0")
	g.portal.AddZip("ver-e", "1.0.0")
	id := g.world20("Base")
	plan := "/worlds/" + id + "/mods/plan"
	_, two := g.getStatus(plan + "?kind=install&name=ver-d&name=ver-e")
	if strings.Contains(two, `class="plan-versions"`) {
		t.Error("the version lists are still a fieldset of their own")
	}
	if n := strings.Count(two, `id="plan-versions-hint"`); n != 1 {
		t.Errorf("%d version hints, want 1", n)
	}
	for _, n := range []string{"ver-d", "ver-e"} {
		found := false
		for _, m := range planRowRe.FindAllStringSubmatch(two, -1) {
			if strings.Contains(m[1], `href="https://mods.factorio.com/mod/`+n+`"`) {
				found = strings.Contains(m[1], `id="mod-`+n+`-version"`)
			}
		}
		if !found {
			t.Errorf("%s's version list is not in its row", n)
		}
	}
}

// SPEC 9.3: the tab draws an empty place for Change version, so nothing
// moves under a thumb, and the status fills it only for a mod the portal
// has another release of on the world's line, on or off. A mod with no
// other release, one with others only for another line, one the portal
// lacks and a folder mod never get it.
func TestStatusGivesChangeVersionOnlyWithAnotherRelease(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("ver-two", "1.0.0")
	g.portal.AddZip("ver-two", "1.1.0")
	g.portal.AddZip("ver-off", "1.0.0")
	g.portal.AddZip("ver-off", "2.0.0")
	g.portal.AddZip("ver-solo", "1.0.0")
	g.portal.AddZip("ver-line", "1.0.0")
	g.portal.AddZipFor("1.1", "ver-line", "0.9.0")
	id := g.world20("Base", "ver-two_1.1.0", "ver-off_2.0.0", "ver-solo_1.0.0", "ver-line_1.0.0", "zz-not-on-portal_1.0.0")
	list := `{"mods":[{"name":"base","enabled":true},{"name":"ver-off","enabled":false}]}`
	if err := os.WriteFile(filepath.Join(g.modsDir(id), "mod-list.json"), []byte(list), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(g.modsDir(id), "folder-mod"), 0o750); err != nil {
		t.Fatal(err)
	}
	filled := func(name string) string { return `<span id="` + slotID("version", name) + `" hx-swap-oob="true"><a ` }

	_, tab := g.getStatus(modsPath(id))
	wantIn(t, "tab", tab, `<span id="`+slotID("version", "ver-two")+`" hidden></span>`)
	if strings.Contains(tab, "Change version") || strings.Contains(tab, slotID("version", "folder-mod")) {
		t.Error("the tab draws Change version before the status, or gives a folder mod a place for it")
	}
	_, body := g.getStatus(modsPath(id) + "/status")
	wantIn(t, "status", body, filled("ver-two"), filled("ver-off"), "version-ver-off=2.0.0")
	for _, none := range []string{"ver-solo", "ver-line", "zz-not-on-portal", "folder-mod"} {
		if strings.Contains(body, slotID("version", none)) {
			t.Errorf("the status gives %s Change version", none)
		}
	}

	// A portal that cannot be reached lists no release, so none is offered.
	g.portal.FailAPI(http.StatusInternalServerError)
	other := g.world20("Other", "ver-x_1.0.0")
	_, body = g.getStatus(modsPath(other) + "/status")
	wantIn(t, "portal down", body, "could not reach the mod portal")
	if strings.Contains(body, "hx-swap-oob") {
		t.Error("an unreachable portal fills a row's slot")
	}
}

// A world briefly away, as during a restore, makes the planner's read of
// its mods fail with fs.ErrNotExist. The status then says nothing: no slot
// filled, no error, no unreachable portal.
func TestStatusOfAWorldAwaySaysNothing(t *testing.T) {
	g := newModsRig(t, true)
	g.portal.AddZip("ver-two", "1.0.0")
	g.portal.AddZip("ver-two", "1.1.0")
	id := g.world20("Base", "ver-two_1.1.0")
	// The page still finds the world, but its mods cannot be read.
	if err := os.Remove(filepath.Join(g.modsDir(id), "..", world.MetaFile)); err != nil {
		t.Fatal(err)
	}
	code, body := g.getStatus(modsPath(id) + "/status")
	if code != http.StatusOK {
		t.Fatalf("status %d\n%s", code, body)
	}
	if out := strings.TrimSpace(body); out != "" {
		t.Errorf("a world away renders %q", out)
	}
	if g.portal.FullCalls("ver-two") != 0 {
		t.Error("the portal was asked about a world away")
	}
}

// An asked mod kept at its version is left out of Kept only when its
// version list shows it; without the portal's releases it stays listed.
func TestKeptHidesAnAskedModOnlyWithAVersionList(t *testing.T) {
	keep := mods.Change{Name: "a", Action: mods.ActKeep, Why: mods.Reason{Code: mods.WhyAsked}}
	p := ModPlanPage{Form: planForm{Kind: mods.KindUpdate, Names: []string{"a"}}, Plan: mods.Plan{Changes: []mods.Change{keep}}}
	if got := p.Kept(); len(got) != 1 || got[0].Name != "a" {
		t.Errorf("without releases: kept %v", got)
	}
	p.Plan.Releases = map[string][]string{"a": {"1.0.0"}}
	if got := p.Kept(); len(got) != 0 {
		t.Errorf("with releases: kept %v", got)
	}
	// A key with no release for the world's line still gets a version list.
	p.Plan.Releases = map[string][]string{"a": nil}
	if got := p.Kept(); len(got) != 0 {
		t.Errorf("with a nil release list: kept %v", got)
	}
}
