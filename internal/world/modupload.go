package world

import (
	"archive/zip"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// Refusals of a mod zip (SPEC 9.5, 14.6).
var (
	ErrModZip    = errors.New("this is not a mod zip: it has no readable info.json in a top-level folder")
	ErrModName   = errors.New("the mod's info.json gives a name or version Foreman cannot use as a file name")
	ErrModTooBig = errors.New("the mod zip is too big")
	// ErrModArchive is also an ErrModZip, so every page that words a
	// refused mod zip words this one. It names no entry: the names come
	// from the file.
	ErrModArchive error = modArchiveError{}
)

type modArchiveError struct{}

func (modArchiveError) Error() string {
	return "the mod zip holds an entry Foreman refuses: an unsafe path, a link, a damaged entry, or more data than a mod may unpack to"
}

func (modArchiveError) Is(target error) bool { return target == ErrModZip }

// maxModExpanded is the most bytes the entries of a mod zip may unpack to
// together, twice the largest zip opened (SPEC 14.6).
const maxModExpanded = 2 * MaxModZip

var modVersionRE = regexp.MustCompile(`^\d+(\.\d+){1,3}$`)

// maxModNameLen keeps <name>_<version>.zip inside a file name's 255 bytes.
const maxModNameLen = 200

// ReadModZip reads the info.json of the mod zip at path, such as an
// uploaded or downloaded file, and refuses one Foreman cannot name safely
// or that is not whole: every entry is checked and read to its end, since
// the game will read them all (SPEC 9.5, 9.12, 14.6). The zip is placed as
// ModFileName(info).
func ReadModZip(path string) (ModInfo, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return ModInfo{}, err
	}
	defer func() { _ = root.Close() }()
	return readModZipIn(root, filepath.Base(path))
}

// readModZipIn is ReadModZip for the file name inside root.
func readModZipIn(root *os.Root, name string) (ModInfo, error) {
	f, st, err := openRegular(root, name)
	if err != nil {
		return ModInfo{}, err
	}
	defer func() { _ = f.Close() }()
	if st.Size() > MaxModZip {
		return ModInfo{}, ErrModTooBig
	}
	info, ok := readZipInfo(f, st.Size())
	if !ok {
		return ModInfo{}, ErrModZip
	}
	if !ValidModName(info.Name) || !ValidModVersion(info.Version) {
		return ModInfo{}, ErrModName
	}
	if err := checkModArchive(f, st.Size()); err != nil {
		return ModInfo{}, err
	}
	return info, nil
}

// checkModArchive checks every entry of a mod zip: a safe slash-separated
// path, a regular file or folder, and a total that unpacks to at most
// maxModExpanded, first as declared and then as read. Each file is read to
// its end, so a damaged entry or a checksum that does not match fails
// here, before the game is stopped, and not when the game loads it.
// readZipInfo has already counted the entries.
func checkModArchive(r io.ReaderAt, size int64) error {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return ErrModZip
	}
	var declared uint64
	// Two entries for one path, even differing only in case or as a file
	// and a folder, unpack differently by tool and file system, so what was
	// checked may not be what the game loads.
	seen := map[string]bool{}
	files := map[string]bool{}
	parents := map[string]bool{}
	for _, zf := range zr.File {
		if !safeEntryName(zf.Name) {
			return ErrModArchive
		}
		key := strings.ToLower(strings.TrimSuffix(zf.Name, "/"))
		if seen[key] {
			return ErrModArchive
		}
		seen[key] = true
		if !zf.Mode().IsDir() {
			files[key] = true
		}
		for p := path.Dir(key); p != "."; p = path.Dir(p) {
			parents[p] = true
		}
		mode := zf.Mode()
		if !mode.IsRegular() && !mode.IsDir() {
			return ErrModArchive
		}
		if zf.UncompressedSize64 > maxModExpanded-declared {
			return ErrModArchive
		}
		declared += zf.UncompressedSize64
	}
	for p := range parents {
		if files[p] {
			return ErrModArchive
		}
	}
	left := int64(maxModExpanded)
	for _, zf := range zr.File {
		if zf.Mode().IsDir() {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			return ErrModArchive
		}
		n, err := io.Copy(io.Discard, io.LimitReader(rc, left+1))
		_ = rc.Close()
		if err != nil || n > left {
			return ErrModArchive
		}
		left -= n
	}
	return nil
}

// safeEntryName accepts a zip entry path of slash-separated parts, each
// neither empty, "." nor "..", with no backslash or control character. A
// folder's name may end in one slash.
func safeEntryName(name string) bool {
	if name == "" || strings.ContainsRune(name, '\\') {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return false
		}
	}
	for _, part := range strings.Split(strings.TrimSuffix(name, "/"), "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

// ValidModVersion accepts a mod version Foreman can name a zip with: two to
// four dotted numbers.
func ValidModVersion(v string) bool { return modVersionRE.MatchString(v) }

// ModFileName is the file name the game looks for: <name>_<version>.zip.
func ModFileName(info ModInfo) string {
	return info.Name + "_" + info.Version + ".zip"
}

// ValidModName refuses a name that could leave the mods folder, hide
// itself, look like a leftover of an interrupted write, or carry control
// characters.
func ValidModName(name string) bool {
	if name == "" || len(name) > maxModNameLen || strings.HasPrefix(name, ".") {
		return false
	}
	if strings.ContainsAny(name, `/\`) || strings.Contains(name, "..") {
		return false
	}
	for _, r := range name {
		if unicode.IsControl(r) || r == unicode.ReplacementChar {
			return false
		}
	}
	return true
}
