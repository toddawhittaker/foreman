package web

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/world"
)

// pageFieldNames is every name the Custom page's form gives a setting other
// than a planet's control, on any line: the map's own fields and every map
// settings field.
func pageFieldNames() []string {
	names := []string{mgWidth, mgHeight, mgStart, mgPeaceful, mgNoEnemies, mgRaw,
		mgMapType, mgMoistureScale, mgAuxScale, mgMoistureBias, mgAuxBias}
	for _, g := range msGroups {
		for _, d := range g.defs {
			names = append(names, msPrefix+d.path)
		}
	}
	slices.Sort(names)
	return names
}

// SPEC 21.7: set_new_map takes every setting the Custom page does, under the
// page's own names, and its schema lists each with the page's limits.
func TestMCPSetNewMapSchemaListsThePagesSettings(t *testing.T) {
	r := newNMRig(t)
	tool := mcpTools(t, r.cs)["set_new_map"]
	var schema struct {
		Properties map[string]struct {
			Properties map[string]struct {
				Description string `json:"description"`
			} `json:"properties"`
		} `json:"properties"`
	}
	b, _ := json.Marshal(tool.InputSchema)
	if err := json.Unmarshal(b, &schema); err != nil {
		t.Fatal(err)
	}
	settings := schema.Properties["settings"].Properties
	var got []string
	for name := range settings {
		got = append(got, name)
	}
	slices.Sort(got)
	if want := pageFieldNames(); !slices.Equal(got, want) {
		t.Errorf("settings %q, want the page's %q", got, want)
	}
	for _, g := range msGroups {
		for _, d := range g.defs {
			if d.hi == 0 {
				continue
			}
			limits := shown(d.lo, 1) + " to " + shown(d.hi, 1)
			if desc := settings[msPrefix+d.path].Description; !strings.Contains(desc, limits) {
				t.Errorf("%s says %q, without the page's limits %s", d.path, desc, limits)
			}
		}
	}
	if !strings.Contains(tool.Description, "settings") {
		t.Errorf("the description does not mention settings: %s", tool.Description)
	}
}

// SPEC 21.7, 5.6: the map's own fields and the map settings save as the
// page saves them.
func TestMCPSetNewMapSettingsWriteBothFiles(t *testing.T) {
	r := newNMRig(t)
	id := r.newMapWorld("Fresh", "2.1.24", true)
	res, out := call(t, r.cs, "set_new_map", map[string]any{"world_id": id, "preset": "default", "seed": "7", "settings": map[string]any{
		"mg.width": 2000, "mg.height": 1500, "mg.start": 200, "mg.peaceful": true, "mg.moisture.bias": 0.25,
		"ms.pollution.enabled": false, "ms.pollution.ageing": 150, "ms.enemy_expansion.max_expansion_cooldown": 90,
		"ms.difficulty_settings.technology_price_multiplier": 3,
	}})
	if res.IsError {
		t.Fatalf("set_new_map: %s", resultText(res))
	}
	if out["modified"] != true {
		t.Errorf("result: %s", asJSON(out))
	}
	var mg struct {
		Width, Height float64
		Start         float64        `json:"starting_area"`
		Peaceful      bool           `json:"peaceful_mode"`
		Props         map[string]any `json:"property_expression_names"`
	}
	file := r.config(id, world.MapGenSettingsFile)
	if !file.Found || json.Unmarshal(file.Data, &mg) != nil {
		t.Fatalf("map-gen-settings.json: %+v", file)
	}
	if mg.Width != 2000 || mg.Height != 1500 || mg.Start != 2 || !mg.Peaceful {
		t.Errorf("map-gen-settings.json: %s", file.Data)
	}
	if !strings.Contains(string(file.Data), "0.25") {
		t.Errorf("the moisture bias is not saved: %s", file.Data)
	}
	var ms struct {
		Pollution struct {
			Enabled bool    `json:"enabled"`
			Ageing  float64 `json:"ageing"`
		} `json:"pollution"`
		Expansion struct {
			MaxCooldown float64 `json:"max_expansion_cooldown"`
		} `json:"enemy_expansion"`
		Difficulty struct {
			Price float64 `json:"technology_price_multiplier"`
		} `json:"difficulty_settings"`
	}
	file = r.config(id, world.MapSettingsFile)
	if !file.Found || json.Unmarshal(file.Data, &ms) != nil {
		t.Fatalf("map-settings.json: %+v", file)
	}
	if ms.Pollution.Enabled || ms.Pollution.Ageing != 1.5 || ms.Expansion.MaxCooldown != 90*3600 || ms.Difficulty.Price != 3 {
		t.Errorf("map-settings.json: %+v", ms)
	}
}

// SPEC 21.7, 5.6: a setting is checked as the page checks it, and one the
// world's game version does not have refuses the call; nothing is saved.
func TestMCPSetNewMapSettingsAreCheckedAsThePageChecksThem(t *testing.T) {
	r := newNMRig(t)
	id := r.newMapWorld("Fresh", "2.1.24", true)
	old := r.newMapWorld("Old", "1.1.110", false)
	for _, tc := range []struct {
		world    string
		settings map[string]any
		want     string
	}{
		{id, map[string]any{"ms.pollution.ageing": 401}, "400"},
		{id, map[string]any{"ms.enemy_expansion.min_expansion_distance": 9, "ms.enemy_expansion.max_expansion_distance": 3}, "distance"},
		{id, map[string]any{"mg.start": 123}, "starting area"},
		{id, map[string]any{"mg.moisture.bias": 0.07}, "bias"},
		{id, map[string]any{"ms.difficulty_settings.recipe_difficulty": "1"}, "ms.difficulty_settings.recipe_difficulty"},
		{old, map[string]any{"ms.asteroids.spawning_rate": 200}, "ms.asteroids.spawning_rate"},
		{old, map[string]any{"mg.no_enemies": true}, "mg.no_enemies"},
	} {
		before := fmt.Sprintf("%+v", r.meta(tc.world).NewMap)
		res, _ := call(t, r.cs, "set_new_map", map[string]any{"world_id": tc.world, "settings": tc.settings})
		if !res.IsError || !strings.Contains(strings.ToLower(resultText(res)), strings.ToLower(tc.want)) {
			t.Errorf("%v: %s, want a refusal naming %q", tc.settings, resultText(res), tc.want)
		}
		if after := fmt.Sprintf("%+v", r.meta(tc.world).NewMap); after != before || r.config(tc.world, world.MapSettingsFile).Found {
			t.Errorf("%v: a refused call saved %s", tc.settings, after)
		}
	}
	res, _ := call(t, r.cs, "set_new_map", map[string]any{"world_id": id, "map_exchange_string": ">>>abc<<<", "settings": map[string]any{"mg.peaceful": true}})
	if !res.IsError || !strings.Contains(resultText(res), "alone") {
		t.Errorf("settings beside a map exchange string: %s", resultText(res))
	}
}

// A bias of -0, or one so small it rounds to 0 from below, posts as the
// form's "0", as one rounding to 0 from above does, and a box posts "on".
func TestNewMapSettingsFormValues(t *testing.T) {
	for _, v := range []float64{math.Copysign(0, -1), -1e-9, 1e-9} {
		got := (&mcpNewMapSettings{MoistureB: &v}).formValues()[mgMoistureBias]
		if got != "0" {
			t.Errorf("bias %v posts %q, want 0", v, got)
		}
	}
	on := true
	if got := (&mcpNewMapSettings{Peaceful: &on}).formValues()[mgPeaceful]; got != "on" {
		t.Errorf("a ticked box posts %q", got)
	}
}
