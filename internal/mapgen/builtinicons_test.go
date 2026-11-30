package mapgen

import (
	"fmt"
	"testing"

	"github.com/toddawhittaker/foreman/internal/modsettings"
)

// TestIconIndexRefusesEveryBuiltinMod checks that the icon index refuses an
// icon under each built-in mod of every supported line, and under "core",
// so no Wube art is served (SPEC 10.8, 14.10). The icon index cannot read
// the lines itself, as this package imports it, so a line that adds a
// built-in mod fails here until the icon index's list has it too.
func TestIconIndexRefusesEveryBuiltinMod(t *testing.T) {
	names := []string{"base", "core"}
	for _, l := range supported {
		names = append(names, l.SpaceAgeMods...)
		names = append(names, l.AlwaysOnMods...)
	}
	const keep = `{"kind":"item","name":"keep","path":"__keepmod__/ok.png","size":64}`
	for _, name := range names {
		doc := fmt.Sprintf(`{"mods":{%q:"2.0.0","keepmod":"1.0.0"},"icons":[%s,`+
			`{"kind":"item","name":"a","path":"__%s__/graphics/a.png","size":64}]}`, name, keep, name)
		x, err := modsettings.DecodeIconIndex([]byte(doc))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, ok := x.Lookup("item", "keep"); !ok {
			t.Errorf("%s: the ordinary mod's icon was lost", name)
		}
		if _, ok := x.Lookup("item", "a"); ok || x.Dropped != 1 {
			t.Errorf("%s: an icon under a built-in mod was kept", name)
		}
	}
}
