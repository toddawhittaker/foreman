package modportal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/toddawhittaker/foreman/internal/world"
)

// Mod fetches one mod with all its releases from /api/mods/{name}/full. A
// mod the portal does not know is ErrNotOnPortal. At most four of these
// requests run at once, however many callers there are.
func (c *Client) Mod(ctx context.Context, name string) (Mod, error) {
	if !world.ValidModName(name) {
		return Mod{}, ErrNotOnPortal
	}
	if m, ok := c.mods.get(name, c.now()); ok {
		return cloneMod(m), nil
	}
	if _, ok := c.missing.get(name, c.now()); ok {
		return Mod{}, ErrNotOnPortal
	}
	select {
	case c.full <- struct{}{}:
		defer func() { <-c.full }()
	case <-ctx.Done():
		return Mod{}, requestError(ctx.Err())
	}
	body, err := c.get(ctx, c.base+"/api/mods/"+url.PathEscape(name)+"/full", maxFull)
	if err != nil {
		var se *statusError
		if errors.As(err, &se) && se.code == 404 {
			c.missing.put(name, struct{}{}, c.now())
			return Mod{}, ErrNotOnPortal
		}
		return Mod{}, err
	}
	m, err := parseMod(name, body)
	if err != nil {
		return Mod{}, err
	}
	c.mods.put(name, m, c.now())
	return cloneMod(m), nil
}

// KnownMissing says the portal has answered "no such mod" for name and the
// answer is still cached. It never asks the portal.
func (c *Client) KnownMissing(name string) bool {
	_, ok := c.missing.get(name, c.now())
	return ok
}

// ModResult is the outcome of one mod in Mods.
type ModResult struct {
	Mod Mod
	Err error
}

// Mods fetches many mods at once for the planner (the four-request limit of
// Mod still holds). Every name asked for has an entry in the result.
func (c *Client) Mods(ctx context.Context, names []string) map[string]ModResult {
	out := make(map[string]ModResult, len(names))
	seen := map[string]bool{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		wg.Add(1)
		go func() {
			defer wg.Done()
			m, err := c.Mod(ctx, name)
			mu.Lock()
			out[name] = ModResult{Mod: m, Err: err}
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

// parseMod reads a /full reply for the mod asked as name. A reply about
// another mod is refused, so it is never cached under name. The portal
// matches names without regard to case, so a reply that differs from name
// only in case is the same mod. Both names must be valid mod names.
func parseMod(name string, body []byte) (Mod, error) {
	var doc struct {
		Name       string `json:"name"`
		Title      string `json:"title"`
		Summary    string `json:"summary"`
		Downloads  int    `json:"downloads_count"`
		Deprecated bool   `json:"deprecated"`
		Releases   []struct {
			DownloadURL string `json:"download_url"`
			FileName    string `json:"file_name"`
			SHA1        string `json:"sha1"`
			Version     string `json:"version"`
			ReleasedAt  string `json:"released_at"`
			Info        struct {
				FactorioVersion string   `json:"factorio_version"`
				Dependencies    []string `json:"dependencies"`
			} `json:"info_json"`
		} `json:"releases"`
	}
	if err := json.Unmarshal(body, &doc); err != nil || !world.ValidModName(doc.Name) || !world.ValidModName(name) || !equalASCIIFold(doc.Name, name) {
		return Mod{}, fmt.Errorf("%w: the mod reply is not valid", ErrUnreachable)
	}
	m := Mod{
		Name:       doc.Name,
		Title:      world.CleanTitle(doc.Title),
		Summary:    doc.Summary,
		Downloads:  doc.Downloads,
		Deprecated: doc.Deprecated,
	}
	for _, r := range doc.Releases {
		rel := Release{
			Version:         r.Version,
			FileName:        r.FileName,
			DownloadURL:     r.DownloadURL,
			SHA1:            r.SHA1,
			FactorioVersion: r.Info.FactorioVersion,
			Dependencies:    r.Info.Dependencies,
			ReleasedAt:      parseReleasedAt(r.ReleasedAt),
		}
		// SPEC 9.13, 14.10: a release is named <name>_<version>.zip with a
		// version a staged zip may have, and downloads from a portal path,
		// or it is not offered, since Foreman could never install it.
		if !installable(doc.Name, rel) {
			continue
		}
		m.Releases = append(m.Releases, rel)
	}
	// The portal lists oldest first; the contract says so, so sort rather
	// than trust it.
	slices.SortStableFunc(m.Releases, func(a, b Release) int {
		return world.CompareVersions(a.Version, b.Version)
	})
	return m, nil
}

// equalASCIIFold reports whether a and b are equal but for ASCII case.
// strings.EqualFold also folds Unicode, so the Kelvin sign would match k,
// and equal byte lengths do not rule that out ("ssK" and "ſſk" are both
// five bytes); every byte outside A-Z must match exactly.
func equalASCIIFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range len(a) {
		if lowerASCII(a[i]) != lowerASCII(b[i]) {
			return false
		}
	}
	return true
}

func lowerASCII(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

// installable reports whether a release of the mod name passes every check
// the download and the staged zip make before it is fetched.
func installable(name string, r Release) bool {
	if !world.ValidModVersion(r.Version) || r.FileName != name+"_"+r.Version+".zip" || checkRelease(r) != nil {
		return false
	}
	_, err := downloadPath(r.DownloadURL)
	return err == nil
}

// parseReleasedAt reads the portal's release date. A date that is missing or
// not RFC 3339 is the zero time, so a bad date never fails a search.
func parseReleasedAt(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// cloneMod copies the slices, so a caller cannot change what the cache holds.
func cloneMod(m Mod) Mod {
	rels := make([]Release, len(m.Releases))
	for i, r := range m.Releases {
		r.Dependencies = append([]string(nil), r.Dependencies...)
		rels[i] = r
	}
	m.Releases = rels
	return m
}

// safeName accepts a release version or file name that is safe as a URL path part and as a file name
// part: not empty, no slash or backslash, no "..", no leading dot, no control
// character.
func safeName(s string) bool {
	if s == "" || s[0] == '.' || strings.Contains(s, "..") || strings.ContainsAny(s, `/\`) {
		return false
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}
