package mapgen

// Map type, moisture and terrain type: the Terrain tab's settings that the
// game keeps in property_expression_names (SPEC 5.6).

// ElevationKey is the property_expression_names key the map type sets.
const ElevationKey = "elevation"

// MapTypes returns the map types Nauvis offers on a line: the game's noise
// expressions meant for elevation, the default ("elevation") first. Other
// planets keep their own elevation. It returns nil for an unknown line.
func MapTypes(line string) []string {
	return append([]string(nil), parsed[line].MapTypes...)
}

// TerrainKeys are the property_expression_names keys of the moisture and
// terrain type sliders: the scales (stored as their inverse, a frequency)
// and the biases.
type TerrainKeys struct {
	MoistureScale, AuxScale, MoistureBias, AuxBias string
}

// The terrain keys of 1.1 and of the 2.x lines, as their example files name
// them. The sliders' steps are not in the game's data; they were observed in
// the game's map generator on every line by the owner, 2026-11-06.
var (
	terrainKeys11 = TerrainKeys{"control-setting:moisture:frequency:multiplier", "control-setting:aux:frequency:multiplier",
		"control-setting:moisture:bias", "control-setting:aux:bias"}
	terrainKeys2x = TerrainKeys{"control:moisture:frequency", "control:aux:frequency", "control:moisture:bias", "control:aux:bias"}
)

// TerrainKeysOf returns a line's keys, and false for an unknown line.
func TerrainKeysOf(line string) (TerrainKeys, bool) {
	l, ok := named(line)
	return l.terrain, ok
}
