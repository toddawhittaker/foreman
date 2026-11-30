package world

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/toddawhittaker/foreman/internal/secret"
)

// RCONPasswordFile is the world's RCON password, relative to the world's
// folder. The game's start wrapper reads it inside the container.
const RCONPasswordFile = ConfigDir + "/rconpw"

// rconPasswordMode lets the game's group read the file and nobody else.
const rconPasswordMode fs.FileMode = 0o640

// maxRCONPassword is the largest password file that is read.
const maxRCONPassword = 1024

// errRCONPasswordEmpty is returned when the file holds no password.
var errRCONPasswordEmpty = errors.New("the world's RCON password file is empty")

// RCONPassword returns the world's RCON password, creating the file with a
// random password when it is missing (SPEC 14.8). A file already there is
// only read, after narrowing its mode. A world a newer Foreman wrote is not
// changed (SPEC 5.1): its file is read as it is, and a missing one is
// ErrNewerFormat. world.json is read just before each change, so one
// swapped in meanwhile is caught. The value leaves this package only as a
// secret.Secret.
func (m *Manager) RCONPassword(id string) (secret.Secret, error) {
	root, err := m.OpenWorld(id)
	if err != nil {
		return secret.Secret{}, err
	}
	defer func() { _ = root.Close() }()
	if _, err := root.Lstat(RCONPasswordFile); errors.Is(err, fs.ErrNotExist) {
		if err := m.createRCONPassword(root); err != nil {
			return secret.Secret{}, err
		}
		return readRCONPassword(root)
	}
	if err := m.changeableNow(root); errors.Is(err, ErrNewerFormat) {
		return readRCONPassword(root)
	}
	if err := narrowRCONPassword(root); err != nil {
		return secret.Secret{}, fmt.Errorf("narrow the RCON password file to 0640: %w", err)
	}
	return readRCONPassword(root)
}

// createRCONPassword writes a new password file unless one exists. A world
// a newer Foreman wrote gets none: that is ErrNewerFormat.
func (m *Manager) createRCONPassword(root *os.Root) error {
	// Checked first so a newer world is not touched at all, and again
	// before the link.
	if _, err := readChangeable(root); errors.Is(err, ErrNewerFormat) {
		return err
	}
	if err := Mkdir(root, ConfigDir); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return err
	}
	// Write a finished temp file, then link it into place: the password
	// file only ever appears complete, and a file made meanwhile by another
	// process is never replaced (link fails if the target exists).
	f, temp, err := createPasswordTemp(root, ConfigDir)
	if err != nil {
		return fmt.Errorf("create the RCON password file: %w", err)
	}
	defer func() { _ = root.Remove(temp) }()
	_, err = f.WriteString(hex.EncodeToString(buf) + "\n")
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("create the RCON password file: %w", err)
	}
	if err := m.changeableNow(root); errors.Is(err, ErrNewerFormat) {
		return err
	}
	err = root.Link(temp, RCONPasswordFile)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("create the RCON password file: %w", err)
	}
	return syncDir(root, ConfigDir)
}

// createPasswordTemp is CreateTemp for the password (SPEC 14.8).
func createPasswordTemp(root *os.Root, dir string) (*os.File, string, error) {
	return createTempMode(root, dir, rconPasswordMode)
}

// narrowRCONPassword takes away any permission beyond 0640 from an existing
// password file, such as one restored before restores narrowed it.
func narrowRCONPassword(root *os.Root) error {
	info, err := root.Lstat(RCONPasswordFile)
	if err != nil || !info.Mode().IsRegular() {
		return nil // readRCONPassword reports it
	}
	perm := info.Mode().Perm()
	if perm&^rconPasswordMode == 0 {
		return nil
	}
	return root.Chmod(RCONPasswordFile, perm&rconPasswordMode)
}

// readRCONPassword reads the password file in a world.
// Anything but a small regular file, a link included, is an error
// (SPEC 14.8).
func readRCONPassword(root *os.Root) (secret.Secret, error) {
	b, err := ReadSmallFile(root, RCONPasswordFile, maxRCONPassword)
	if err != nil {
		return secret.Secret{}, err
	}
	pw := strings.TrimSpace(string(b))
	if pw == "" {
		return secret.Secret{}, errRCONPasswordEmpty
	}
	return secret.New(pw), nil
}
