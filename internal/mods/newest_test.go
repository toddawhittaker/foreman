package mods

import (
	"context"
	"maps"
	"testing"

	"github.com/toddawhittaker/foreman/internal/modportal"
	"github.com/toddawhittaker/foreman/internal/savefile"
	"github.com/toddawhittaker/foreman/internal/world"
)

// relAt is a release with a download path, so two releases of one version
// can be told apart.
func relAt(v, line, path string, deps ...string) modportal.Release {
	r := rel(v, line, deps...)
	r.DownloadURL = path
	return r
}

// newestCases are a mod's releases, oldest first as the portal client
// sorts them, and the newest on the 2.0 line: the version and, for two
// releases of one version, which of them.
var newestCases = []struct {
	name     string
	releases []modportal.Release
	version  string
	path     string
}{
	{"one release", []modportal.Release{relAt("1.0.0", "2.0", "/download/a")}, "1.0.0", "/download/a"},
	{"newest of several", []modportal.Release{
		relAt("1.0.0", "2.0", "/download/a"), relAt("1.1.0", "2.0", "/download/b"), relAt("1.2.0", "2.0", "/download/c"),
	}, "1.2.0", "/download/c"},
	{"another line in between", []modportal.Release{
		relAt("1.0.0", "2.0", "/download/a"), relAt("1.1.0", "2.1", "/download/b"), relAt("1.2.0", "2.0", "/download/c"),
	}, "1.2.0", "/download/c"},
	{"the newest is on another line", []modportal.Release{
		relAt("1.0.0", "2.0", "/download/a"), relAt("1.1.0", "2.0", "/download/b"), relAt("1.2.0", "2.1", "/download/c"),
	}, "1.1.0", "/download/b"},
	{"two releases of one version", []modportal.Release{
		relAt("1.0.0", "2.0", "/download/a"), relAt("1.1.0", "2.0", "/download/b"), relAt("1.1.0", "2.0", "/download/c"),
	}, "1.1.0", "/download/c"},
	{"none on the line", []modportal.Release{relAt("1.0.0", "1.1", "/download/a")}, "", ""},
}

// Installing a mod takes its newest release on the world's line.
func TestResolveTakesTheNewestReleaseOnTheLine(t *testing.T) {
	for _, tc := range newestCases {
		t.Run(tc.name, func(t *testing.T) {
			p := resolve(t, portal{"a": tc.releases}, World{}, Request{Kind: KindInstall, Names: []string{"a"}})
			c, ok := change(p, "a")
			if tc.version == "" {
				if ok || !hasConflict(p, ConflictNoRelease, "a") {
					t.Fatalf("plan %+v, want no change and a no-release conflict", p)
				}
				return
			}
			if !ok || c.To != tc.version || c.Release == nil || c.Release.DownloadURL != tc.path {
				t.Fatalf("change %+v, want %s from %s", c, tc.version, tc.path)
			}
		})
	}
}

// A limit another mod sets skips the newest release for the newest that
// meets it, past a release on another line.
func TestResolveTakesTheNewestReleaseThatMeetsTheLimits(t *testing.T) {
	p := portal{
		"a": {relAt("1.0.0", "2.0", "/download/a"), relAt("1.1.0", "2.0", "/download/b"),
			relAt("1.1.5", "2.1", "/download/c"), relAt("1.2.0", "2.0", "/download/d")},
		"b": {rel("1.0.0", "2.0", "a < 1.2.0")},
	}
	plan := resolve(t, p, World{}, Request{Kind: KindInstall, Names: []string{"b"}})
	wantChange(t, plan, "a", ActInstall, "1.1.0", by("b"))
	if c, _ := change(plan, "a"); c.Release == nil || c.Release.DownloadURL != "/download/b" {
		t.Errorf("release %+v, want /download/b", c.Release)
	}
}

// The newest release of an offered mod decides whether it fits: a limit
// that only the newest release meets, past one on another line.
func TestOfferFitsByItsNewestReleaseOnTheLine(t *testing.T) {
	for _, tc := range []struct {
		name     string
		releases []modportal.Release
		fits     bool
	}{
		{"newest on the line meets the limit", []modportal.Release{rel("1.0.0", "2.0"), rel("1.1.0", "2.1"), rel("1.2.0", "2.0")}, true},
		{"only another line meets the limit", []modportal.Release{rel("1.0.0", "2.0"), rel("1.1.0", "2.0"), rel("1.2.0", "2.1")}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := portal{
				"opt": tc.releases,
				"top": {rel("1.0.0", "2.0", "? opt >= 1.2.0")},
			}
			plan := resolve(t, p, World{}, Request{Kind: KindInstall, Names: []string{"top"}})
			if got := len(plan.Optional) == 1 && plan.Optional[0].Name == "opt"; got != tc.fits {
				t.Errorf("offered %+v, unavailable %+v; want fits %v", plan.Optional, plan.Unavailable, tc.fits)
			}
		})
	}
}

// statusWorlds is a world with fixed mods for Planner.Status.
type statusWorlds struct{ mods []world.InstalledMod }

func (s statusWorlds) Get(context.Context, string) (world.Summary, error) {
	return world.Summary{GameVersion: game}, nil
}
func (s statusWorlds) Mods(string) ([]world.InstalledMod, error)      { return s.mods, nil }
func (s statusWorlds) ModsFingerprint(string) (string, error)         { return "", nil }
func (s statusWorlds) SaveMods(string, string) (savefile.Save, error) { return savefile.Save{}, nil }
func (s statusWorlds) PreStartCheck(string) (world.PreCheck, error)   { return world.PreCheck{}, nil }
func (p portal) Mod(ctx context.Context, name string) (modportal.Mod, error) {
	return p.lookup(ctx, name)
}
func (p portal) Mods(ctx context.Context, names []string) map[string]modportal.ModResult {
	out := map[string]modportal.ModResult{}
	for _, n := range names {
		m, err := p.lookup(ctx, n)
		out[n] = modportal.ModResult{Mod: m, Err: err}
	}
	return out
}

// The Mods tab's update, its gone-version flag and its Change version
// choice all read the newest release on the world's line.
func TestStatusReadsTheNewestReleaseOnTheLine(t *testing.T) {
	for _, tc := range newestCases {
		t.Run(tc.name, func(t *testing.T) {
			// 0.9.0 is older than every release, and not on the portal.
			pl := &Planner{Worlds: statusWorlds{[]world.InstalledMod{installed("a", "0.9.0", true)}}, Portal: portal{"a": tc.releases}}
			st, err := pl.Status(context.Background(), "w")
			if err != nil {
				t.Fatal(err)
			}
			var update, gone string
			if len(st.Updates) == 1 {
				update = st.Updates[0].To
			}
			for _, f := range st.Flags {
				if f.Code == FlagVersionGone {
					gone = f.Update
				}
			}
			if update != tc.version || gone != tc.version {
				t.Errorf("update %q, gone flag offers %q; want %q", update, gone, tc.version)
			}
			want := map[string]string{}
			if tc.version != "" {
				want["a"] = "0.9.0"
			}
			if !maps.Equal(st.Changeable, want) {
				t.Errorf("changeable %v, want %v", st.Changeable, want)
			}
		})
	}
}

// Change version has nothing to offer when the only release on the line
// is the installed one, even with another line's release after it.
func TestStatusChangeableIgnoresTheInstalledRelease(t *testing.T) {
	releases := []modportal.Release{rel("1.0.0", "2.0"), rel("1.1.0", "2.1")}
	pl := &Planner{Worlds: statusWorlds{[]world.InstalledMod{installed("a", "1.0.0", true)}}, Portal: portal{"a": releases}}
	st, err := pl.Status(context.Background(), "w")
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Changeable) != 0 || len(st.Updates) != 0 {
		t.Errorf("changeable %v, updates %v; want none", st.Changeable, st.Updates)
	}
}

func TestNewestDepsReadsTheNewestReleaseOnTheLine(t *testing.T) {
	m := modportal.Mod{Releases: []modportal.Release{
		rel("1.0.0", "2.0", "old"), rel("1.1.0", "2.1", "other line"), rel("1.2.0", "2.0", "new"), rel("1.3.0", "2.1", "other line"),
	}}
	if got := NewestDeps(m, "2.0"); len(got) != 1 || got[0] != "new" {
		t.Errorf("NewestDeps = %v, want [new]", got)
	}
}
