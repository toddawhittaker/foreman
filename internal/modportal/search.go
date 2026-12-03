package modportal

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/toddawhittaker/foreman/internal/world"
)

// listEntry is one mod of the portal's list, with the lower-case forms the
// search compares against.
type listEntry struct {
	hit         Hit
	name, title string
}

// Search finds mods for a game line such as "2.0". The portal's own search
// needs a login, which SPEC 9.11 keeps out of search, so the whole list for
// the line is fetched once, kept for 15 minutes, and searched here. Every
// word of the query must appear in a mod's name or title. A mod named
// exactly like the query comes first; the rest go by downloads, then name.
// It returns every match; the page shows them a page at a time (SPEC 9.1).
func (c *Client) Search(ctx context.Context, line, query string) ([]Hit, error) {
	q := strings.ToLower(strings.TrimSpace(query))
	words := strings.Fields(q)
	if len(words) == 0 {
		return nil, nil
	}
	list, err := c.modList(ctx, line)
	if err != nil {
		return nil, err
	}
	var exact, rest []Hit
	for _, e := range list {
		switch {
		case e.name == q:
			exact = append(exact, e.hit)
		case matchesAll(e, words):
			rest = append(rest, e.hit)
		}
	}
	for _, group := range [][]Hit{exact, rest} {
		sort.Slice(group, func(i, j int) bool {
			if group[i].Downloads != group[j].Downloads {
				return group[i].Downloads > group[j].Downloads
			}
			return group[i].Name < group[j].Name
		})
	}
	return append(exact, rest...), nil
}

// matchesAll reports whether each word is in the mod's name or title.
func matchesAll(e listEntry, words []string) bool {
	for _, w := range words {
		if !strings.Contains(e.name, w) && !strings.Contains(e.title, w) {
			return false
		}
	}
	return true
}

func (c *Client) modList(ctx context.Context, line string) ([]listEntry, error) {
	if !validLine(line) {
		return nil, fmt.Errorf("modportal: %q is not a game line", line)
	}
	if l, ok := c.lists.get(line, c.now()); ok {
		return l, nil
	}
	q := url.Values{"page_size": {"max"}, "version": {line}}
	body, err := c.get(ctx, c.base+"/api/mods?"+q.Encode(), maxList)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Results []struct {
			Name      string `json:"name"`
			Title     string `json:"title"`
			Summary   string `json:"summary"`
			Downloads int    `json:"downloads_count"`
			Latest    *struct {
				Version    string `json:"version"`
				ReleasedAt string `json:"released_at"`
				Info       struct {
					FactorioVersion string `json:"factorio_version"`
				} `json:"info_json"`
			} `json:"latest_release"`
		} `json:"results"`
	}
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("%w: the mod list is not valid JSON", ErrUnreachable)
	}
	list := make([]listEntry, 0, len(doc.Results))
	for _, r := range doc.Results {
		// A hit offers an install, so a mod Foreman could never install
		// is left out (SPEC 9.1, 14.10).
		if r.Latest == nil || !world.ValidModName(r.Name) || !world.ValidModVersion(r.Latest.Version) {
			continue
		}
		list = append(list, listEntry{
			hit: Hit{
				Name:            r.Name,
				Title:           world.CleanTitle(r.Title),
				Summary:         r.Summary,
				LatestVersion:   r.Latest.Version,
				FactorioVersion: r.Latest.Info.FactorioVersion,
				Downloads:       r.Downloads,
				ReleasedAt:      parseReleasedAt(r.Latest.ReleasedAt),
			},
			name:  strings.ToLower(r.Name),
			title: strings.ToLower(world.CleanTitle(r.Title)),
		})
	}
	c.lists.put(line, list, c.now())
	return list, nil
}

// validLine accepts "major.minor" with digits only.
func validLine(s string) bool {
	parts := strings.Split(s, ".")
	if len(parts) != 2 {
		return false
	}
	for _, p := range parts {
		if p == "" || len(p) > 3 || strings.Trim(p, "0123456789") != "" {
			return false
		}
	}
	return true
}
