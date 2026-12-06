package world

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/toddawhittaker/foreman/internal/savefile"
)

const (
	// maxInfoJSON caps what is read from a mod's info.json.
	maxInfoJSON = 64 << 10
	// MaxModZip is the largest mod zip opened: a ceiling only. The mod upload
	// setting is the real limit and cannot be set above it (SPEC 14.6, 14.10).
	MaxModZip = 2048 << 20
	// maxModZipEntries is the most files a mod zip may list before it is
	// left unread.
	maxModZipEntries = 10000
	// listedMods is how many mod names the mod version problem names.
	listedMods = 5
	// maxShownModName is the longest mod name shown, in characters.
	maxShownModName = 100
	// maxModTitle is the longest mod title kept from info.json, in
	// characters; a title is untrusted text.
	maxModTitle = 100
)

// modGameVersions returns, for each mod the game would load that has a zip
// in the world's mods folder, the Factorio version its info.json declares,
// as major.minor. The game loads a zip that mod-list.json does not mention
// and turns it on, so only a mod listed as off is left out. A mod whose zip
// or info.json cannot be read, or that names no version, is left out too:
// no information is not a problem.
func modGameVersions(root *os.Root, mods modList, running string) map[string]string {
	builtin := BuiltinMods(running)
	out := map[string]string{}
	for name, file := range newestZips(root) {
		if mods.disabled[name] || slices.Contains(builtin, name) {
			continue
		}
		if v := gameMinor(zipFactorioVersion(root, path.Join(ModsDir, file))); v != "" {
			out[name] = v
		}
	}
	return out
}

// OtherLine returns the major.minor a mod's info.json factorio_version
// names when it is not gameVersion's line, which the game refuses to load
// (SPEC 7.4); "" when they match or either cannot be read.
func OtherLine(factorioVersion, gameVersion string) string {
	made, want := gameMinor(factorioVersion), gameMinor(gameVersion)
	if made == "" || want == "" || made == want {
		return ""
	}
	return made
}

// newestZips is NewestZips, with no mods for a folder that cannot be read:
// no information is not a problem to its callers.
func newestZips(root *os.Root) map[string]string {
	out, _ := NewestZips(root)
	return out
}

// CompareVersions compares two dotted numbers such as "1.10.2", as -1, 0 or
// 1; a missing part, or one that is not a number, counts as 0.
func CompareVersions(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(pa), len(pb)) {
		var x, y uint64
		if i < len(pa) {
			x, _ = strconv.ParseUint(pa[i], 10, 32)
		}
		if i < len(pb) {
			y, _ = strconv.ParseUint(pb[i], 10, 32)
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

// zipFactorioVersion reads "factorio_version" from the info.json inside a
// mod's zip: the zip holds one top-level folder, and the file is in it.
// It returns "" when anything is missing or unreadable, and for a zip over
// the size or entry limit.
func zipFactorioVersion(root *os.Root, name string) string {
	info, ok := zipModInfo(root, name)
	if !ok {
		return ""
	}
	return info.FactorioVersion
}

// ModInfo is what a mod's info.json says about it.
type ModInfo struct {
	Name, Version, FactorioVersion string
	// Title is the display name, cleaned and cut to maxModTitle; "" when
	// info.json gives none.
	Title string
	// Dependencies are the raw strings, such as "? other >= 1.2".
	Dependencies []string
}

// zipInfoCache holds what each installed zip's info.json said, so listing a
// world's mods on every page view does not re-open every zip. One entry per
// path; a changed size or modification time reads the zip again.
var zipInfoCache = struct {
	sync.Mutex
	m map[string]cachedZipInfo
}{m: map[string]cachedZipInfo{}}

type cachedZipInfo struct {
	size  int64
	mtime time.Time
	info  ModInfo
	ok    bool
}

// zipModInfo reads the info.json of the mod zip name inside root.
func zipModInfo(root *os.Root, name string) (ModInfo, bool) {
	key := filepath.Join(root.Name(), name)
	if st, err := root.Lstat(name); err == nil && st.Mode().IsRegular() {
		zipInfoCache.Lock()
		c, hit := zipInfoCache.m[key]
		zipInfoCache.Unlock()
		if hit && c.size == st.Size() && c.mtime.Equal(st.ModTime()) {
			return cloneModInfo(c.info), c.ok
		}
	}
	f, st, err := openRegular(root, name)
	if err != nil {
		return ModInfo{}, false
	}
	defer func() { _ = f.Close() }()
	info, ok := readZipInfo(f, st.Size())
	zipInfoCache.Lock()
	zipInfoCache.m[key] = cachedZipInfo{size: st.Size(), mtime: st.ModTime(), info: info, ok: ok}
	zipInfoCache.Unlock()
	return cloneModInfo(info), ok
}

// cloneModInfo copies info so a caller cannot change the cached slice.
func cloneModInfo(info ModInfo) ModInfo {
	info.Dependencies = slices.Clone(info.Dependencies)
	return info
}

// readZipInfo reads info.json from a mod zip: the zip holds one top-level
// folder, and the file is in it. ok is false when anything is missing or
// unreadable, and for a zip over the size, entry or header-byte limit.
func readZipInfo(r io.ReaderAt, size int64) (ModInfo, bool) {
	if size > MaxModZip || modZipDirOver(r, size) {
		return ModInfo{}, false
	}
	zr, err := zip.NewReader(r, size)
	if err != nil || len(zr.File) > maxModZipEntries {
		return ModInfo{}, false
	}
	for _, zf := range zr.File {
		dir, file, found := strings.Cut(zf.Name, "/")
		if !found || dir == "" || file != "info.json" {
			continue
		}
		return readInfoJSON(zf)
	}
	return ModInfo{}, false
}

// modZipDirOver reports whether a mod zip's central directory holds more
// than maxModZipEntries entries or more than savefile.MaxZipDirBytes bytes
// of headers. zip.NewReader builds every entry, with its name, extra field
// and comment, before anyone can count them, so a crafted zip would cost
// that much memory on every page that lists mods (SPEC 14.6).
func modZipDirOver(r io.ReaderAt, size int64) bool {
	return savefile.DirOver(r, size, maxModZipEntries, savefile.MaxZipDirBytes)
}

// readInfoJSON reads an info.json inside a zip, up to maxInfoJSON bytes.
func readInfoJSON(zf *zip.File) (ModInfo, bool) {
	rc, err := zf.Open()
	if err != nil {
		return ModInfo{}, false
	}
	defer func() { _ = rc.Close() }()
	// One byte over the limit tells a file over it from one that fits.
	b, err := io.ReadAll(io.LimitReader(rc, maxInfoJSON+1))
	if err != nil || len(b) > maxInfoJSON {
		return ModInfo{}, false
	}
	return parseInfoJSON(b)
}

// parseInfoJSON decodes info.json. Dependencies of an odd shape are left
// out rather than spoiling the rest.
func parseInfoJSON(b []byte) (ModInfo, bool) {
	var doc struct {
		Name            string          `json:"name"`
		Version         string          `json:"version"`
		Title           string          `json:"title"`
		FactorioVersion string          `json:"factorio_version"`
		Dependencies    json.RawMessage `json:"dependencies"`
	}
	if json.Unmarshal(b, &doc) != nil {
		return ModInfo{}, false
	}
	info := ModInfo{Name: doc.Name, Version: doc.Version, FactorioVersion: doc.FactorioVersion, Title: CleanTitle(doc.Title)}
	if len(doc.Dependencies) > 0 {
		_ = json.Unmarshal(doc.Dependencies, &info.Dependencies)
	}
	// Non-nil says info.json was read; nil is kept for "could not be read".
	if info.Dependencies == nil {
		info.Dependencies = []string{}
	}
	return info, true
}

// CleanTitle makes a mod's untrusted title safe to show: CleanText, cut to
// maxModTitle characters.
func CleanTitle(t string) string { return CutText(CleanText(t), maxModTitle) }

// CleanText makes untrusted portal or info.json text safe to show: control
// and format characters (such as bidirectional overrides and zero-width
// spaces) become spaces, and outer space goes.
func CleanText(t string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, t))
}

// CutText cuts t to at most n characters, marking the cut with an ellipsis.
func CutText(t string, n int) string {
	if r := []rune(t); len(r) > n {
		t = strings.TrimSpace(string(r[:n])) + "…"
	}
	return t
}

// modVersionMismatch finds mods made for another Factorio than the world's
// pinned game version, which the game runs. It returns that version and
// each mismatched mod with the major.minor it was made for.
func modVersionMismatch(root *os.Root, meta Meta, mods modList) (running string, wrong map[string]string) {
	running = meta.GameVersion
	want := gameMinor(running)
	if want == "" {
		return running, nil
	}
	for name, v := range modGameVersions(root, mods, running) {
		if OtherLine(v, running) != "" {
			if wrong == nil {
				wrong = map[string]string{}
			}
			wrong[name] = v
		}
	}
	return running, wrong
}

// modVersionProblem words the refusal for mods made for another Factorio
// than the one the game runs. mods maps each mismatched mod to the
// major.minor it was made for.
func modVersionProblem(worldName string, running string, mods map[string]string) Problem {
	byVersion := map[string][]string{}
	for name, v := range mods {
		byVersion[v] = append(byVersion[v], name)
	}
	versions := make([]string, 0, len(byVersion))
	for v, names := range byVersion {
		slices.Sort(names)
		versions = append(versions, v)
	}
	// Largest group first.
	slices.SortFunc(versions, func(a, b string) int {
		if d := len(byVersion[b]) - len(byVersion[a]); d != 0 {
			return d
		}
		return CompareVersions(a, b)
	})

	p := Problem{Kind: ProblemModGameVersion, World: worldName, GameVersion: running}
	var text strings.Builder
	for i, v := range versions {
		names := byVersion[v]
		shown, more := shownMods(names)
		p.Groups = append(p.Groups, ModGroup{Version: v, Count: len(names), Shown: shown, More: more})
		count, object := fmt.Sprintf("%d of its mods were", len(names)), "them"
		if len(names) == 1 {
			count, object = "1 of its mods was", "it"
		}
		if i == 0 {
			fmt.Fprintf(&text, "%s cannot run on Factorio %s: ", worldName, running)
		} else {
			text.WriteString(" ")
		}
		fmt.Fprintf(&text, "%s made for Factorio %s, and the game refuses to load %s: %s.", count, v, object, listNames(names))
	}
	// A world's version only moves up (SPEC 10.3), so advise a newer
	// version only, never an older one.
	if newerSupportedLine(versions[0], running) {
		p.UpdateTo = versions[0]
		fmt.Fprintf(&text, " Update the world's game version to a %s release, or update its mods.", versions[0])
	} else {
		p.Minor = gameMinor(running)
		fmt.Fprintf(&text, " Update its mods to versions made for Factorio %s.", p.Minor)
	}
	p.Text = text.String()
	return p
}

// newerSupportedLine reports whether minor (such as "2.1") is a line
// Foreman runs and is newer than the running game version.
func newerSupportedLine(minor, running string) bool {
	return SupportedGameVersion(minor+".0") && CompareVersions(minor, gameMinor(running)) > 0
}

// listNames joins the first listedMods names, each cut to a sensible length,
// and counts the rest.
func listNames(names []string) string {
	cut, rest := shownMods(names)
	out := strings.Join(cut, ", ")
	if rest > 0 {
		out += fmt.Sprintf(" and %d more", rest)
	}
	return out
}

// shownMods is the first listedMods names, each cut to length, and how many
// are left out.
func shownMods(names []string) ([]string, int) {
	shown := names[:min(len(names), listedMods)]
	cut := make([]string, len(shown))
	for i, n := range shown {
		cut[i] = n
		if r := []rune(n); len(r) > maxShownModName {
			cut[i] = string(r[:maxShownModName]) + "…"
		}
	}
	return cut, len(names) - len(shown)
}
