// Package mapgen holds the game's own map-generation data for each supported
// line (SPEC 5.6, 10.8): preset names, planets, autoplace controls and the
// default map-gen-settings file. It was read from the real game images and is
// embedded, so nothing is looked up or downloaded at run time (SPEC 4.2).
// "go generate" re-reads it; see extract.go.
package mapgen

//go:generate go run extract.go

import (
	"embed"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
)

//go:embed data
var files embed.FS

// Control categories, as the game names them.
const (
	CategoryResource = "resource"
	CategoryTerrain  = "terrain"
	CategoryCliff    = "cliff"
	CategoryEnemy    = "enemy"
)

// Control is one autoplace control: a setting with its own frequency and
// size, and richness when the game offers it for the control.
type Control struct {
	Name     string `json:"name"`
	Category string `json:"category"`
	Richness bool   `json:"richness"`
	// CanBeDisabled says the game's map generator offers an on/off box for
	// the control.
	CanBeDisabled bool `json:"can_be_disabled"`
}

type planet struct {
	Name     string    `json:"name"`
	SpaceAge bool      `json:"space_age"`
	Controls []Control `json:"controls"`
}

type lineData struct {
	GameVersion string   `json:"game_version"`
	Presets     []string `json:"presets"`
	Planets     []planet `json:"planets"`
	MapTypes    []string `json:"map_types"`
}

// GameLine is one supported game line and what the rest of Foreman needs to
// know about it.
type GameLine struct {
	// Name is the line as "major.minor", such as "2.0".
	Name string
	// SpaceAgeMods are the Space Age DLC mods the line ships; none when the
	// line has no Space Age (SPEC 9.7).
	SpaceAgeMods []string
	// AlwaysOnMods are built-in mods that are not part of Space Age and stay
	// enabled with Space Age off.
	AlwaysOnMods []string

	// onePlanet says the line has a single surface and no planets (SPEC 5.6).
	onePlanet bool
	// terrain names the moisture and terrain type sliders' keys.
	terrain TerrainKeys
	// rules are the line's achievement rules beyond its enemy controls.
	rules []achievementRule
	// layoutChanges are the patches at which the map-settings layout
	// changes, in order; none when the line has one layout throughout.
	layoutChanges []int
}

// supported is the one list of supported game lines, oldest first. Adding a
// line starts here, with its data under data/ (SPEC 10.8).
var supported = []GameLine{
	{Name: "1.1", onePlanet: true, terrain: terrainKeys11, rules: rules11},
	{Name: "2.0", SpaceAgeMods: []string{"elevated-rails", "quality", "space-age"},
		terrain: terrainKeys2x, rules: concat(rules2x, rules20)},
	{Name: "2.1", SpaceAgeMods: []string{"elevated-rails", "quality", "space-age"}, AlwaysOnMods: []string{"recycler"},
		terrain: terrainKeys2x, rules: concat(rules2x, rules21),
		layoutChanges: []int{DispatchCooldownAddedIn, PollutionRestoreRemovedIn}},
}

// BuiltinMods lists the game's own mods on every supported line: "base",
// then each line's always-on and Space Age mods, each once. Their art is
// Wube's, so the icon index never serves it (SPEC 14.10).
func BuiltinMods() []string {
	out := []string{"base"}
	for _, l := range supported {
		for _, m := range slices.Concat(l.AlwaysOnMods, l.SpaceAgeMods) {
			if !slices.Contains(out, m) {
				out = append(out, m)
			}
		}
	}
	return out
}

// Labeller gives the text of a localised name as the game's data reports it,
// ready to show, and false when the name does not resolve. modsettings makes
// one from a language's locale sections. A nil Labeller resolves nothing.
type Labeller func(loc json.RawMessage) (string, bool)

func (l Labeller) label(loc json.RawMessage, name string) string {
	if l != nil {
		if s, ok := l(loc); ok {
			return s
		}
	}
	return name
}

// HasSpaceAge reports whether the line ships Space Age (SPEC 9.7).
func (l GameLine) HasSpaceAge() bool { return len(l.SpaceAgeMods) > 0 }

// OnePlanet reports whether the line has a single surface and no planets
// (SPEC 5.6).
func (l GameLine) OnePlanet() bool { return l.onePlanet }

func concat[T any](a, b []T) []T { return append(slices.Clone(a), b...) }

// named returns the supported line with that exact name ("2.0").
func named(name string) (GameLine, bool) {
	for _, l := range supported {
		if l.Name == name {
			return l, true
		}
	}
	return GameLine{}, false
}

// Lines lists the names of the supported game lines, oldest first.
var Lines = func() []string {
	names := make([]string, len(supported))
	for i, l := range supported {
		names[i] = l.Name
	}
	return names
}()

var (
	// dottedRE is a version of two or more dotted numbers: "2.0", "2.0.77".
	dottedRE = regexp.MustCompile(`^(\d+\.\d+)(?:\.\d+)*$`)
	// patchRE is an exact patch release, with no leading zeros in the patch.
	patchRE = regexp.MustCompile(`^(\d+\.\d+)\.(?:0|[1-9][0-9]*)$`)
)

// LineOf returns the supported line a version belongs to. The version is
// dotted numbers: a line ("2.0") or a release ("2.0.77"). It reports false
// for a line Foreman does not support and for anything not dotted numbers.
// The returned slices are copies.
func LineOf(version string) (GameLine, bool) {
	m := dottedRE.FindStringSubmatch(version)
	if m == nil {
		return GameLine{}, false
	}
	l, ok := named(m[1])
	if !ok {
		return GameLine{}, false
	}
	l.SpaceAgeMods = slices.Clone(l.SpaceAgeMods)
	l.AlwaysOnMods = slices.Clone(l.AlwaysOnMods)
	return l, true
}

// Line returns the game line ("2.0") of an exact patch release ("2.0.77").
// It reports false for a line Foreman does not support and for anything that
// is not a full patch release (SPEC 10.7, 10.8).
func Line(version string) (string, bool) {
	m := patchRE.FindStringSubmatch(version)
	if m == nil {
		return "", false
	}
	l, ok := LineOf(m[1])
	return l.Name, ok
}

// parsed is each line's data. The embedded data is part of the
// binary, so a failure here is a build mistake, not a run-time condition.
var parsed = func() map[string]lineData {
	m := map[string]lineData{}
	for _, l := range Lines {
		b, err := files.ReadFile("data/" + l + "/data.json")
		if err != nil {
			panic(fmt.Sprintf("mapgen: %v", err))
		}
		var d lineData
		if err := json.Unmarshal(b, &d); err != nil {
			panic(fmt.Sprintf("mapgen: data/%s/data.json: %v", l, err))
		}
		m[l] = d
	}
	return m
}()

// DataVersion returns the game version a line's data was read from, or ""
// for an unknown line.
func DataVersion(line string) string { return parsed[line].GameVersion }

// Presets returns the names the game accepts for --preset on a line, in the
// order its map generator lists them. It returns nil for an unknown line.
func Presets(line string) []string {
	return append([]string(nil), parsed[line].Presets...)
}

// Planets returns the planets a new world on a line has, Nauvis first: only
// Nauvis without Space Age, and always on 1.1, which has no Space Age.
func Planets(line string, spaceAge bool) []string {
	var out []string
	for _, p := range parsed[line].Planets {
		if spaceAge || !p.SpaceAge {
			out = append(out, p.Name)
		}
	}
	return out
}

// Controls returns a planet's autoplace controls in the game's order. It
// returns nil when the line has no such planet. A planet from Space Age is
// returned even if the caller has not asked for Space Age: use Planets to
// know which planets a world has.
func Controls(line, planet string) []Control {
	for _, p := range parsed[line].Planets {
		if p.Name == planet {
			return append([]Control(nil), p.Controls...)
		}
	}
	return nil
}

// DefaultMapGen returns the game's example map-gen-settings.json for a line,
// as shipped: keys that start with "_" are comments the game ignores. It
// returns nil for an unknown line.
func DefaultMapGen(line string) []byte { return read(line, "map-gen-settings.json") }

func read(line, name string) []byte {
	if _, ok := parsed[line]; !ok {
		return nil
	}
	b, err := files.ReadFile("data/" + line + "/" + name)
	if err != nil {
		return nil
	}
	return b
}

// SpaceAgeStarMap returns the star map of Space Age's own places on a line:
// the five planets, the solar system edge and the shattered planet, with their
// routes, as the game places them. It was read from the real game with the
// rest of the line's data. It returns false for a line without Space Age.
func SpaceAgeStarMap(line string) (StarMap, bool) {
	b := read(line, "starmap.json")
	if b == nil {
		return StarMap{}, false
	}
	m, err := DecodeStarMap(b)
	if err != nil {
		// The embedded data is part of the binary, so this is a build
		// mistake, as with parsed above.
		panic(fmt.Sprintf("mapgen: data/%s/starmap.json: %v", line, err))
	}
	return m, true
}
