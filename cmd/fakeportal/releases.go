package main

import (
	"net/http"
	"strings"
)

// latestReleases is what factorio.com's release list names as current.
type latestReleases struct {
	Stable       string `json:"stable"`
	Experimental string `json:"experimental"`
}

// serveReleases answers the two release sources the releases client reads
// (SPEC 10.2, 10.7): factorio.com's list of current releases and Docker Hub's
// tag list. Anything else on those hosts is a 404.
func (f *Fake) serveReleases(w http.ResponseWriter, r *http.Request, host string) {
	f.mu.Lock()
	latest, tags := f.latestReleases, append([]string(nil), f.hubTags...)
	f.mu.Unlock()

	switch {
	case host == siteHost && r.URL.Path == latestPath && latest != (latestReleases{}):
		type headless struct {
			Headless string `json:"headless"`
		}
		reply(w, map[string]headless{"stable": {latest.Stable}, "experimental": {latest.Experimental}})
	case host == dockerHost && r.URL.Path == tagsPath:
		// Like Docker Hub, the name parameter keeps the tags that contain it;
		// the whole list is one page, so there is never a next link.
		type tag struct {
			Name string `json:"name"`
		}
		results := []tag{}
		for _, t := range tags {
			if strings.Contains(t, r.URL.Query().Get("name")) {
				results = append(results, tag{t})
			}
		}
		reply(w, map[string]any{"count": len(results), "next": nil, "results": results})
	default:
		http.NotFound(w, r)
	}
}
