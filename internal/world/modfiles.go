package world

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"slices"
)

// ErrModFileNotFound is returned for a mod zip the world does not offer for
// public download (SPEC 14.18).
var ErrModFileNotFound = errors.New("this world offers no mod zip with that name")

// ShareableMods picks, from a world's mod list, the mods the public mods
// page offers: the enabled mods that are not built in, one entry per mod
// name, each the one the game loads, which is the highest version. A folder
// mod is kept, with Local set and no File (SPEC 9.16, 9.15). Where a zip and
// a folder have the same version, the zip wins because it can be downloaded.
func ShareableMods(list []InstalledMod) []InstalledMod {
	var out []InstalledMod
	for _, mod := range list {
		if !mod.Enabled || mod.BuiltIn {
			continue
		}
		i := slices.IndexFunc(out, func(o InstalledMod) bool { return o.Name == mod.Name })
		if i < 0 {
			out = append(out, mod)
			continue
		}
		c := CompareVersions(mod.Version, out[i].Version)
		if c > 0 || c == 0 && out[i].Local && !mod.Local {
			out[i] = mod
		}
	}
	return out
}

// ModShare is a world's shareable mods as they were when it was made, with
// the means to open their zips. Open holds the world to the same folder the
// list was read from, so a world replaced in between serves nothing.
type ModShare struct {
	// Mods are in name order.
	Mods   []InstalledMod
	m      *Manager
	id     string
	opened fs.FileInfo
	// checked holds, for each zip in Mods, the file its identity was read
	// from; Open serves only that same file.
	checked map[string]fs.FileInfo
}

// ModShare reads the world's mod list now (SPEC 14.18).
func (m *Manager) ModShare(id string) (*ModShare, error) {
	root, err := m.OpenWorld(id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	opened, err := root.Stat(".")
	if err != nil {
		return nil, err
	}
	// A link in place of the folder would show another folder's files as mods
	// (SPEC 14.18).
	if info, err := root.Lstat(ModsDir); err == nil && !info.IsDir() {
		return &ModShare{m: m, id: id, opened: opened}, nil
	}
	list, err := m.Mods(id)
	if err != nil {
		return nil, err
	}
	share := &ModShare{m: m, id: id, opened: opened, checked: map[string]fs.FileInfo{}}
	for _, mod := range ShareableMods(list) {
		if !mod.Local {
			info, ok := identifiedZip(root, mod.File)
			if !ok {
				continue
			}
			share.checked[mod.File] = info
		}
		share.Mods = append(share.Mods, mod)
	}
	return share, nil
}

// identifiedZip reports whether the zip file in the mods folder is a mod
// zip: its info.json reads, gives a name and version Foreman accepts, and
// file is <name>_<version>.zip for them. An archive that only sits in the
// folder is not offered to strangers (SPEC 9.16, 14.18); the Mods tab
// still lists it by file name. It returns the file that was read, so the
// download can serve that file and no other.
func identifiedZip(root *os.Root, file string) (fs.FileInfo, bool) {
	p := path.Join(ModsDir, file)
	before, err := root.Lstat(p)
	if err != nil || !before.Mode().IsRegular() {
		return nil, false
	}
	info, ok := zipModInfo(root, p)
	if !ok || !ValidModName(info.Name) || !ValidModVersion(info.Version) || ModFileName(info) != file {
		return nil, false
	}
	after, err := root.Lstat(p)
	if err != nil || !sameFileState(before, after) {
		return nil, false
	}
	return after, true
}

// sameFileState reports whether a and b are the same file, unchanged.
func sameFileState(a, b fs.FileInfo) bool {
	return os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// Open opens one mod zip for download. file must equal, byte for byte, the
// file name of a zip in Mods; a path is never built from anything else. The
// file must be a regular file and not a link. It returns ErrModFileNotFound
// for anything else. The caller closes the file.
func (s *ModShare) Open(file string) (*os.File, fs.FileInfo, error) {
	if file == "" || !slices.ContainsFunc(s.Mods, func(mod InstalledMod) bool { return !mod.Local && mod.File == file }) {
		return nil, nil, ErrModFileNotFound
	}
	root, err := s.m.OpenWorld(s.id)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, ErrModFileNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = root.Close() }()
	now, err := root.Stat(".")
	if err != nil {
		return nil, nil, err
	}
	if !os.SameFile(s.opened, now) {
		return nil, nil, ErrModFileNotFound
	}
	// openDir refuses a link in place of the mods folder, which os.Root would
	// follow while it stays inside the world.
	modsRoot, err := openDir(root, ModsDir)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrNotFolder) {
		return nil, nil, ErrModFileNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = modsRoot.Close() }()
	// openRegular refuses a link too, but with an error that does not tell a
	// refusal from a read failure, so the refusal is told apart here.
	linfo, err := modsRoot.Lstat(file)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !linfo.Mode().IsRegular()) {
		return nil, nil, ErrModFileNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	f, info, err := openRegular(modsRoot, file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, ErrModFileNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	// The file must be the one whose identity ModShare read.
	if want, ok := s.checked[file]; !ok || !sameFileState(want, info) {
		_ = f.Close()
		return nil, nil, ErrModFileNotFound
	}
	return f, info, nil
}
