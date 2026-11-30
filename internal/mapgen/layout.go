package mapgen

import (
	"fmt"
	"strconv"
	"strings"
)

// The 2.1 patches at which the map-settings layout changes (SPEC 5.6). The
// map exchange decoder reads its line-specific fields by the same constants.
const (
	DispatchCooldownAddedIn   = 13 // adds enemy_expansion.build_base_unit_dispatch_cooldown
	PollutionRestoreRemovedIn = 18 // removes pollution.max_pollution_to_restore_trees
)

// splitPatch returns the line and patch of an exact patch release.
func splitPatch(version string) (GameLine, int, bool) {
	name, ok := Line(version)
	if !ok {
		return GameLine{}, 0, false
	}
	patch, err := strconv.Atoi(strings.TrimPrefix(version, name+"."))
	if err != nil {
		return GameLine{}, 0, false
	}
	l, _ := named(name)
	return l, patch, true
}

// MapSettingsLayout names the map-settings layout an exact game version
// ("2.1.24") uses, as the first version that has it ("2.1.18"; "2.0.0" for
// all of 2.0). Two versions with the same name take the same map-settings
// keys. It reports false for an unsupported line or a malformed version.
func MapSettingsLayout(version string) (string, bool) {
	line, patch, ok := splitPatch(version)
	if !ok {
		return "", false
	}
	start := 0
	for _, c := range line.layoutChanges {
		if c <= patch {
			start = c
		}
	}
	return fmt.Sprintf("%s.%d", line.Name, start), true
}

// MapSettingsLayoutEnd returns the first version after an exact version that
// has a different map-settings layout, or "" when the layout never changes
// again or the version is not supported.
func MapSettingsLayoutEnd(version string) string {
	line, patch, ok := splitPatch(version)
	if !ok {
		return ""
	}
	for _, c := range line.layoutChanges {
		if c > patch {
			return fmt.Sprintf("%s.%d", line.Name, c)
		}
	}
	return ""
}
