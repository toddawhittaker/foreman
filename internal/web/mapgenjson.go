package web

// The map-gen-settings.json writer: the form's fields laid over the raw box,
// members kept in their order (DESIGN 8.7).

import (
	"bytes"
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/toddawhittaker/foreman/internal/gamesettings"
	"github.com/toddawhittaker/foreman/internal/mapgen"
)

func rawOrEmpty(s string) []byte {
	if strings.TrimSpace(s) == "" {
		return []byte("{}")
	}
	return []byte(s)
}

// A JSON object whose members keep their order.
type jsonMember struct {
	key string
	val json.RawMessage
}

func orderedMembers(b []byte) ([]jsonMember, bool) {
	dec := json.NewDecoder(bytes.NewReader(b))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, false
	}
	var out []jsonMember
	for dec.More() {
		t, err := dec.Token()
		key, isStr := t.(string)
		if err != nil || !isStr {
			return nil, false
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, false
		}
		out = append(out, jsonMember{key, v})
	}
	return out, true
}

func writeMembers(ms []jsonMember) []byte {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range ms {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(m.key)
		b.Write(k)
		b.WriteByte(':')
		var c bytes.Buffer
		if json.Compact(&c, m.val) != nil {
			c.Reset()
			c.WriteString("null")
		}
		b.Write(c.Bytes())
	}
	b.WriteByte('}')
	return b.Bytes()
}

func indent(b []byte) []byte {
	var out bytes.Buffer
	if json.Indent(&out, b, "", "  ") != nil {
		return b
	}
	return out.Bytes()
}

// rawCovered are the top-level keys the fields decide. For cliff_settings
// and autoplace_controls only the covered members are decided.
func rawCovered(line, key string) bool {
	switch key {
	case "width", "height", "starting_area", "peaceful_mode", "seed":
		return true
	case "no_enemies_mode":
		return line != gamesettings.Line11
	case "terrain_segmentation", "water":
		return line == gamesettings.Line11
	}
	return false
}

// rawPrefill is the raw box as it first opens: the game's example file
// without the keys the fields cover and without its comments.
func rawPrefill(line string) string {
	ms, ok := orderedMembers(mapgen.DefaultMapGen(line))
	if !ok {
		return "{}"
	}
	var keep []jsonMember
	for _, m := range ms {
		switch {
		case strings.HasPrefix(m.key, "_"), rawCovered(line, m.key), m.key == "autoplace_controls":
			continue
		case m.key == "cliff_settings":
			// 2.x sets cliffs through the Nauvis cliff control; this file's
			// block would override the planet's own (SPEC 5.6).
			if line != gamesettings.Line11 {
				continue
			}
			inner, ok := orderedMembers(m.val)
			if !ok {
				continue
			}
			var kept []jsonMember
			for _, im := range inner {
				if strings.HasPrefix(im.key, "_") || im.key == "cliff_elevation_interval" || im.key == "richness" {
					continue
				}
				kept = append(kept, im)
			}
			m.val = writeMembers(kept)
		case m.key == "property_expression_names":
			m.val = withoutCoveredPen(line, m.val)
		}
		keep = append(keep, m)
	}
	return string(indent(writeMembers(keep))) + "\n"
}

// num writes a multiplier without float noise.
func num(v float64) json.RawMessage {
	v = math.Round(v*1e9) / 1e9
	return json.RawMessage(strconv.FormatFloat(v, 'g', -1, 64))
}

// chosen is the step code of every select by field name.
func (f MapGenForm) chosen() map[string]string {
	m := map[string]string{}
	for _, s := range f.selects() {
		m[s.Name] = s.Value
	}
	return m
}

// withPreferred lists m's members, the preferred keys first and then the
// rest in key order.
func withPreferred(m map[string]json.RawMessage, preferred ...string) []jsonMember {
	var out []jsonMember
	seen := map[string]bool{}
	for _, k := range preferred {
		if v, ok := m[k]; ok {
			out = append(out, jsonMember{k, v})
			seen[k] = true
		}
	}
	var rest []string
	for k := range m {
		if !seen[k] {
			rest = append(rest, k)
		}
	}
	sort.Strings(rest)
	for _, k := range rest {
		out = append(out, jsonMember{k, m[k]})
	}
	return out
}

func asMap(ms []jsonMember) map[string]json.RawMessage {
	m := make(map[string]json.RawMessage, len(ms))
	for _, x := range ms {
		m[x.key] = x.val
	}
	return m
}

// buildMapGen lays the fields over the raw object (DESIGN 8.7). ok is false
// only if the raw object, which has been validated, cannot be read.
func buildMapGen(f MapGenForm, rawB []byte) ([]byte, bool) {
	rawMembers, ok := orderedMembers(rawB)
	if !ok {
		return nil, false
	}
	raw := asMap(rawMembers)
	chosen := f.chosen()
	var out []jsonMember
	add := func(k string, v json.RawMessage) { out = append(out, jsonMember{k, v}) }

	width, _ := strconv.ParseUint(f.Width.Value, 10, 32)
	height, _ := strconv.ParseUint(f.Height.Value, 10, 32)
	start, _ := stepValue(chosen[mgStart])
	add("width", json.RawMessage(strconv.FormatUint(width, 10)))
	add("height", json.RawMessage(strconv.FormatUint(height, 10)))
	add("starting_area", num(start))
	add("peaceful_mode", json.RawMessage(strconv.FormatBool(f.Peaceful.Checked)))
	if f.NoEnemies.Name != "" {
		add("no_enemies_mode", json.RawMessage(strconv.FormatBool(f.NoEnemies.Checked)))
	}

	// A setting's multiplier as the file stores it.
	stored := func(planet string, c mgControl, s mgSetting) float64 {
		v, _ := codeValue(chosen[fieldName(planet, c.name, s.key)])
		if s.invert && v != 0 {
			v = 1 / v
		}
		return v
	}

	var rawControls map[string]json.RawMessage
	if b, ok := raw["autoplace_controls"]; ok {
		ms, ok := orderedMembers(b)
		if !ok {
			return nil, false
		}
		rawControls = asMap(ms)
	}
	known := map[string]bool{}
	var controlOrder []jsonMember
	water := map[string]json.RawMessage{} // 1.1 only: stored outside autoplace_controls
	cliff := map[string]json.RawMessage{}
	for _, p := range mgPlanets(f.line, f.cat) {
		for _, c := range p.controls {
			switch {
			case c.topLevel && c.isWater():
				water["terrain_segmentation"] = num(stored(p.name, c, c.settings[0]))
				water["water"] = num(stored(p.name, c, c.settings[1]))
			case c.topLevel:
				cliff["cliff_elevation_interval"] = num(40 / stored(p.name, c, c.settings[0]))
				cliff["richness"] = num(stored(p.name, c, c.settings[1]))
				if c.toggle && !f.resourceOn(p.name, c.name) {
					// 1.1's own off value; on 2.x it would reach every planet.
					cliff["richness"] = num(0)
				}
			default:
				entry := map[string]json.RawMessage{}
				if b, ok := rawControls[c.name]; ok {
					ms, ok := orderedMembers(b)
					if !ok {
						return nil, false
					}
					entry = asMap(ms)
				}
				if known[c.name] {
					// A control shared between planets is one value, written
					// once from the copy resolveShared chose (SPEC 5.6).
					continue
				}
				for _, s := range c.settings {
					entry[s.key] = num(stored(f.sourceOf(p.name, c.name, s.key), c, s))
				}
				if c.toggle && !f.resourceOn(f.sourceOf(p.name, c.name, mgOn), c.name) {
					// The game's own off value; frequency 0 crashes 2.1.
					entry["size"] = num(0)
				}
				known[c.name] = true
				controlOrder = append(controlOrder, jsonMember{c.name, writeMembers(withPreferred(entry, "frequency", "size", "richness"))})
			}
		}
	}
	// Controls only the raw box knows, such as a mod's, are kept as written.
	var extra []string
	for k := range rawControls {
		if !known[k] {
			extra = append(extra, k)
		}
	}
	sort.Strings(extra)
	for _, k := range extra {
		controlOrder = append(controlOrder, jsonMember{k, rawControls[k]})
	}

	for _, m := range withPreferred(water, "terrain_segmentation", "water") {
		add(m.key, m.val)
	}
	add("autoplace_controls", writeMembers(controlOrder))

	if f.line == gamesettings.Line11 {
		// The game's defaults for what the fields do not cover, then the raw
		// box over them, then the fields.
		defaults, _ := orderedMembers(mapgen.DefaultMapGen(f.line))
		merged := map[string]json.RawMessage{}
		for _, src := range []json.RawMessage{asMap(defaults)["cliff_settings"], raw["cliff_settings"]} {
			ms, _ := orderedMembers(src)
			for _, m := range ms {
				if !strings.HasPrefix(m.key, "_") {
					merged[m.key] = m.val
				}
			}
		}
		for k, v := range cliff {
			merged[k] = v
		}
		add("cliff_settings", writeMembers(withPreferred(merged, "name", "cliff_elevation_0", "cliff_elevation_interval", "richness")))
	} else if v, ok := raw["cliff_settings"]; ok {
		add("cliff_settings", v)
	}

	pen, ok := buildPen(f, raw["property_expression_names"], chosen)
	if !ok {
		return nil, false
	}
	add("property_expression_names", pen)

	rest := map[string]json.RawMessage{}
	for k, v := range raw {
		if !rawCovered(f.line, k) && k != "autoplace_controls" && k != "cliff_settings" && k != "property_expression_names" {
			rest[k] = v
		}
	}
	out = append(out, withPreferred(rest)...)

	if seed := f.SeedNumber(); seed != nil {
		add("seed", json.RawMessage(strconv.FormatUint(uint64(*seed), 10)))
	} else {
		add("seed", json.RawMessage("null"))
	}
	return append(indent(writeMembers(out)), '\n'), true
}
