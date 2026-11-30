package world

import (
	"errors"
	"io/fs"
	"os"
	"strings"
)

// SplitModFile splits a mod's file or folder name without ".zip", as the
// game names them: "name_1.2.3" is mod "name" at version "1.2.3". The split
// is at the last underscore, since mod names may hold underscores and
// versions never do, and the version must be two to four dotted numbers.
// Any other name, such as "name" or "name_1", is all name: ok is false and
// name is base. Every reader of a mods folder uses this one rule (SPEC 9).
func SplitModFile(base string) (name, version string, ok bool) {
	if i := strings.LastIndexByte(base, '_'); i > 0 && modVersionRE.MatchString(base[i+1:]) {
		return base[:i], base[i+1:], true
	}
	return base, "", false
}

// NewestZips maps each mod name to the file name of its highest-version
// zip in the mods folder under root, by SplitModFile. A dot-file is left
// out, as Manager.Mods leaves it out. A world with no mods folder has
// none.
func NewestZips(root *os.Root) (map[string]string, error) {
	out := map[string]string{}
	entries, err := fs.ReadDir(root.FS(), ModsDir)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	versions := map[string]string{}
	for _, e := range entries {
		file := e.Name()
		if !e.Type().IsRegular() || strings.HasPrefix(file, ".") || !strings.HasSuffix(file, ".zip") {
			continue
		}
		name, version, _ := SplitModFile(strings.TrimSuffix(file, ".zip"))
		if _, seen := out[name]; !seen || CompareVersions(version, versions[name]) > 0 {
			out[name], versions[name] = file, version
		}
	}
	return out, nil
}
