// Package modportal talks to the Factorio mod portal (SPEC 9.1, 9.12,
// 14.10).
package modportal

import (
	"errors"
	"time"

	"github.com/toddawhittaker/foreman/internal/world"
)

// Release is one release of a mod on the portal.
type Release struct {
	Version         string
	FileName        string // always <name>_<version>.zip
	DownloadURL     string // path on the portal, starting with /download/
	SHA1            string
	FactorioVersion string    // the game line, such as "2.0"
	Dependencies    []string  // raw dependency strings from info.json
	ReleasedAt      time.Time // zero when the portal gave no usable date
}

// Mod is a mod with all its releases.
type Mod struct {
	Name       string
	Title      string
	Summary    string
	Downloads  int
	Deprecated bool
	Releases   []Release // oldest first
}

// Hit is one search result.
type Hit struct {
	Name            string
	Title           string
	Summary         string
	LatestVersion   string
	FactorioVersion string
	Downloads       int
	ReleasedAt      time.Time // of the latest version; zero when unknown
}

// Errors the client returns.
var (
	ErrNotOnPortal  = errors.New("modportal: mod not on the portal")
	ErrUnreachable  = errors.New("modportal: portal unreachable")
	ErrChecksum     = errors.New("modportal: checksum mismatch")
	ErrUnauthorized = errors.New("modportal: username or token refused")
)

// Newest returns the newest release on the game line line whose version ok
// accepts, or nil when there is none. A nil ok accepts every version. It
// compares versions, so the order of Releases does not matter; of two
// releases of one version it returns the later in the list.
func (m Mod) Newest(line string, ok func(version string) bool) *Release {
	at := -1
	for i, r := range m.Releases {
		if r.FactorioVersion != line || (ok != nil && !ok(r.Version)) {
			continue
		}
		if at < 0 || world.CompareVersions(r.Version, m.Releases[at].Version) >= 0 {
			at = i
		}
	}
	if at < 0 {
		return nil
	}
	r := m.Releases[at]
	return &r
}
