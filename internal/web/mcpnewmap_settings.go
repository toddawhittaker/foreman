package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// mcpNewMapSettings are the Custom page's settings other than the planets'
// controls, under the page's own field names, in the units the page shows
// (SPEC 21.7, 5.6). The call's values become the page's post, so the page's
// parser checks them: a test holds these names to the page's fields and
// the descriptions to its limits.
type mcpNewMapSettings struct {
	Width     *float64 `json:"mg.width,omitempty" jsonschema:"the map's width in tiles, a whole number; 0 for no limit"`
	Height    *float64 `json:"mg.height,omitempty" jsonschema:"the map's height in tiles, a whole number; 0 for no limit"`
	Start     *float64 `json:"mg.start,omitempty" jsonschema:"the starting area, percent: 0 for none, or 17, 25, 33, 50, 71, 100, 141, 200, 300, 400 or 600"`
	Peaceful  *bool    `json:"mg.peaceful,omitempty" jsonschema:"peaceful mode: enemies attack only when attacked"`
	NoEnemies *bool    `json:"mg.no_enemies,omitempty" jsonschema:"no enemies at all; not on 1.1"`
	MapType   *string  `json:"mg.map_type,omitempty" jsonschema:"Nauvis's map type: elevation, the default, or another type the game version offers"`
	MoistureS *float64 `json:"mg.moisture.scale,omitempty" jsonschema:"moisture scale, percent: 17, 25, 33, 50, 75, 100, 133, 150, 200, 300, 400 or 600"`
	MoistureB *float64 `json:"mg.moisture.bias,omitempty" jsonschema:"moisture bias, -0.5 to 0.5 in steps of 0.05; 0 is the default"`
	AuxS      *float64 `json:"mg.aux.scale,omitempty" jsonschema:"terrain type scale, percent, as mg.moisture.scale"`
	AuxB      *float64 `json:"mg.aux.bias,omitempty" jsonschema:"terrain type bias, as mg.moisture.bias"`
	Raw       *string  `json:"mg.raw,omitempty" jsonschema:"JSON text of map-gen-settings.json keys no field covers, as the page's raw box takes; the fields win for the keys they cover"`

	ExpansionOn   *bool    `json:"ms.enemy_expansion.enabled,omitempty" jsonschema:"enemy expansion on or off"`
	MinDistance   *float64 `json:"ms.enemy_expansion.min_expansion_distance,omitempty" jsonschema:"minimum expansion distance in chunks, a whole number 1 to 20, at most the maximum"`
	MaxDistance   *float64 `json:"ms.enemy_expansion.max_expansion_distance,omitempty" jsonschema:"maximum expansion distance in chunks, a whole number 2 to 20"`
	MinGroup      *float64 `json:"ms.enemy_expansion.settler_group_min_size,omitempty" jsonschema:"minimum expansion group size, a whole number 1 to 20, at most the maximum; 1.1 and 2.0 only"`
	MaxGroup      *float64 `json:"ms.enemy_expansion.settler_group_max_size,omitempty" jsonschema:"maximum expansion group size, a whole number 1 to 40; 1.1 and 2.0 only"`
	GroupFactor   *float64 `json:"ms.enemy_expansion.evolution_group_size_factor,omitempty" jsonschema:"expansion group size factor, a whole number 1 to 20; 2.1 only"`
	MinCooldown   *float64 `json:"ms.enemy_expansion.min_expansion_cooldown,omitempty" jsonschema:"minimum expansion cooldown in minutes, a whole number 1 to 60, at most the maximum"`
	MaxCooldown   *float64 `json:"ms.enemy_expansion.max_expansion_cooldown,omitempty" jsonschema:"maximum expansion cooldown in minutes, a whole number 5 to 180"`
	EvolutionOn   *bool    `json:"ms.enemy_evolution.enabled,omitempty" jsonschema:"enemy evolution on or off"`
	TimeFactor    *float64 `json:"ms.enemy_evolution.time_factor,omitempty" jsonschema:"evolution time factor in units of 0.0000001, a whole number 0 to 1000"`
	DestroyFactor *float64 `json:"ms.enemy_evolution.destroy_factor,omitempty" jsonschema:"evolution destroy factor in units of 0.00001, a whole number 0 to 1000"`
	PollFactor    *float64 `json:"ms.enemy_evolution.pollution_factor,omitempty" jsonschema:"evolution pollution factor in units of 0.0000001, a whole number 0 to 1000"`
	Recipes       *string  `json:"ms.difficulty_settings.recipe_difficulty,omitempty" jsonschema:"recipe difficulty: 0 for normal, 1 for expensive; 1.1 only"`
	Technology    *string  `json:"ms.difficulty_settings.technology_difficulty,omitempty" jsonschema:"technology difficulty: 0 for normal, 1 for expensive; 1.1 only"`
	Queue         *string  `json:"ms.difficulty_settings.research_queue_setting,omitempty" jsonschema:"research queue: after-victory, always or never; 1.1 only"`
	Price         *float64 `json:"ms.difficulty_settings.technology_price_multiplier,omitempty" jsonschema:"technology price multiplier, a whole number 1 to 100000"`
	PollutionOn   *bool    `json:"ms.pollution.enabled,omitempty" jsonschema:"pollution on or off"`
	Diffusion     *float64 `json:"ms.pollution.diffusion_ratio,omitempty" jsonschema:"pollution diffusion ratio, percent, a whole number 0 to 25"`
	Absorption    *float64 `json:"ms.pollution.ageing,omitempty" jsonschema:"pollution absorption modifier, percent, a whole number 10 to 400"`
	AttackCost    *float64 `json:"ms.pollution.enemy_attack_pollution_consumption_modifier,omitempty" jsonschema:"pollution an enemy attack costs, percent, a whole number 10 to 400"`
	TreeDamage    *float64 `json:"ms.pollution.min_pollution_to_damage_trees,omitempty" jsonschema:"pollution that starts to damage trees, a whole number 0 to 9999"`
	PerTree       *float64 `json:"ms.pollution.pollution_per_tree_damage,omitempty" jsonschema:"pollution a damaged tree absorbs, a whole number 0 to 9999"`
	Asteroids     *float64 `json:"ms.asteroids.spawning_rate,omitempty" jsonschema:"asteroid spawning rate, percent, a whole number 10 to 400; 2.0 and later"`
	Spoiling      *float64 `json:"ms.difficulty_settings.spoil_time_modifier,omitempty" jsonschema:"spoiling rate, percent, a whole number 10 to 1000; 2.0 and later"`
}

// formValues are the settings as the page's form posts them, by field name.
// A box left off is the empty string, which the form does not post.
func (s *mcpNewMapSettings) formValues() map[string]string {
	if s == nil {
		return nil
	}
	b, err := json.Marshal(s)
	if err != nil {
		return nil
	}
	var asked map[string]any
	if json.Unmarshal(b, &asked) != nil {
		return nil
	}
	out := map[string]string{}
	for name, v := range asked {
		switch v := v.(type) {
		case bool:
			out[name] = ""
			if v {
				out[name] = checkboxOn
			}
		case float64:
			// The page posts a bias in hundredths; one off its steps stays
			// off them, so the form refuses it.
			if strings.HasSuffix(name, ".bias") {
				// + 0 turns -0, from a bias of -0 or a tiny negative
				// one, into 0, which the form posts as "0".
				v = math.Round(v*1e6)/1e4 + 0
			}
			out[name] = strconv.FormatFloat(v, 'f', -1, 64)
		case string:
			out[name] = v
		}
	}
	return out
}

// checkboxOn is what a ticked box posts.
const checkboxOn = "on"

// laySettings lays the call's settings over the page's post.
func laySettings(post url.Values, asked map[string]string) {
	for name, v := range asked {
		if v == "" {
			post.Del(name)
		} else {
			post.Set(name, v)
		}
	}
}

// terrainFieldNames are the terrain tab's fields that belong to no control.
var terrainFieldNames = []string{mgMapType, mgMoistureScale, mgAuxScale, mgMoistureBias, mgAuxBias}

// mapFormFields is the name of every field other than a control's that the
// form shows for the world.
func mapFormFields(f MapForm) map[string]bool {
	g := f.MapGen
	names := map[string]bool{g.Width.Name: true, g.Height.Name: true, g.StartingArea.Name: true, g.Peaceful.Name: true, g.Raw.Name: true}
	if g.NoEnemies.Name != "" {
		names[g.NoEnemies.Name] = true
	}
	for _, p := range g.Terrain {
		for _, grp := range p.Groups {
			for _, sel := range grp.Selects {
				if slices.Contains(terrainFieldNames, sel.Name) {
					names[sel.Name] = true
				}
			}
		}
	}
	for _, grp := range f.MapSettings.Groups {
		for _, fl := range grp.Fields {
			names[fl.Name] = true
		}
	}
	return names
}

// settingsNotOffered refuses a setting the world's game version does not
// have, which the form would leave out without a word.
func settingsNotOffered(f MapForm, asked map[string]string) error {
	have := mapFormFields(f)
	var missing []string
	for name := range asked {
		if !have[name] {
			missing = append(missing, name)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	slices.Sort(missing)
	return fmt.Errorf("the map settings were not saved: this world's game version has no %s", strings.Join(missing, ", "))
}

var errSettingsWithExchange = errors.New("map_exchange_string sets the whole map: give it alone, without preset, seed, controls or settings")
