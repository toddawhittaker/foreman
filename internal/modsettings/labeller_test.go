package modsettings

import (
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/mapgen"
)

// A world's planets and controls are labelled from its locale: rich text
// is stripped and a long name is cut, and a name that does not resolve is
// its own label (SPEC 5.6, 14.6).
func TestLabellerLabelsAPlanetFile(t *testing.T) {
	f, err := mapgen.DecodeWorldPlanets("2.0", []byte(`{
	  "planets":[{"name":"vulcanus","localised_name":["space-location-name.vulcanus"],"autoplace_controls":{"calcite":{},"long":{}}}],
	  "autoplace_controls":[
	    {"name":"calcite","category":"resource","localised_name":["autoplace-control-names.calcite"]},
	    {"name":"long","category":"resource","localised_name":["s.long"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	c := f.Labelled(Labeller(LocaleSections{
		"space-location-name":     {"vulcanus": "[planet=vulcanus] Vulcanus"},
		"autoplace-control-names": {"calcite": "[entity=calcite]"},
		"s":                       {"long": strings.Repeat("x", 300)},
	}))
	if c.Planets[0].Label != "Vulcanus" {
		t.Errorf("planet label %q", c.Planets[0].Label)
	}
	if c.Controls["calcite"].Label != "calcite" {
		t.Errorf("a label empty once stripped is %q, want the name", c.Controls["calcite"].Label)
	}
	if n := len([]rune(c.Controls["long"].Label)); n != MaxLabelChars {
		t.Errorf("long label has %d characters, want %d", n, MaxLabelChars)
	}
}

func TestLabellerLabelsAStarMap(t *testing.T) {
	m, err := mapgen.DecodeStarMap([]byte(`{"locations":[
	  {"name":"nauvis","localised_name":["space-location-name.nauvis"]},
	  {"name":"vulcanus","localised_name":["space-location-name.vulcanus"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	got := m.Labelled(Labeller(LocaleSections{"space-location-name": {"nauvis": "[planet=nauvis] Nauvis"}}))
	if got.Locations[0].Label != "Nauvis" || got.Locations[1].Label != "vulcanus" {
		t.Errorf("labels %q, %q", got.Locations[0].Label, got.Locations[1].Label)
	}
}
