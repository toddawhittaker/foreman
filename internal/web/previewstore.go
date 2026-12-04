package web

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/resource"
	"github.com/toddawhittaker/foreman/internal/territory"
)

// previewTTL is how long a preview's pictures are kept (SPEC 5.6).
const previewTTL = 15 * time.Minute

// The pictures held at once: 8 users' previews and 160 MiB in all, so a few
// admins cannot fill the memory (SPEC 5.6, 14.3). One user's Space Age set at
// the largest size is about 35 MB, so a second user does not evict it; a
// world's mods can add planets, hence the room above that.
const (
	maxPreviews     = 8
	maxPreviewBytes = 160 << 20
)

// maxStarMapBytes is the largest star map file kept with a preview; it
// counts against maxPreviewBytes like the pictures. A file drawn from the
// largest star map the game's file may hold, 256 locations and 1,024 routes
// (SPEC 5.6), stays well under it; a larger one is not kept or shown.
const maxStarMapBytes = 8 << 20

// previewEntry is one user's current preview: the pictures drawn so far
// from one set of settings, under a random token, and Vulcanus's demolisher
// territories once they are read, and each planet's resource amounts once
// counted. bytes counts them all.
type previewEntry struct {
	token   string
	key     previewKey // the settings drawn
	name    string     // the world name typed, for download names
	seed    string
	expires time.Time
	planets []string // in the order drawn
	images  map[string][]byte
	// flat are the planets whose picture is almost all one color, worked
	// out once as each picture is kept (SPEC 5.6).
	flat        map[string]bool
	territories *territory.Result
	size        int                         // the side, in pixels, of the pictures the territories are read for
	resources   map[string]*resource.Result // by planet
	// starmap is the world's star map as its SVG file, or nil for none.
	starmap []byte
	bytes   int
}

// previewStore holds each user's current preview (SPEC 5.6). Nothing else
// is served from it, and only to the user it belongs to.
type previewStore struct {
	mu     sync.Mutex
	now    func() time.Time
	byUser map[int64]*previewEntry
	order  []int64 // least recently added to first
	// charts are the real-game pictures, oldest first, kept apart from the
	// previews: no time limit drops them (SPEC 5.6).
	charts []*chartEntry
	// charting are the users whose real-game picture is being drawn (SPEC 14.3).
	charting map[int64]bool
}

func newPreviewStore(now func() time.Time) *previewStore {
	return &previewStore{now: now, byUser: map[int64]*previewEntry{}}
}

// missing returns the planets the user's current preview lacks for these
// settings, and the preview's token when it has all of them. A picture of
// other settings counts when its planet's share of them is the same; the
// preview then moves to these settings. It renames the preview, since the
// name is not part of the key.
func (p *previewStore) missing(user int64, key previewKey, name string, planets []string) (string, []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sweepLocked()
	e, ok := p.byUser[user]
	if !ok {
		return "", planets
	}
	var out []string
	for _, pl := range planets {
		if _, ok := e.images[pl]; !ok || e.key.planet(pl) != key.planet(pl) {
			out = append(out, pl)
		}
	}
	if len(out) > 0 {
		return "", out
	}
	if e.key.all != key.all {
		return p.keepLocked(user, p.joinLocked(user, key, e.seed), name), nil
	}
	e.name = name
	e.expires = p.now().Add(previewTTL)
	return e.token, nil
}

// add keeps new pictures and returns the preview's token. Pictures of the
// same settings join the user's current preview; other settings replace
// it. Other users' previews go, oldest first, to keep the limits. The
// planets are kept in order, the world's planet order (its catalogue's), so
// a planet drawn again after a change of its own settings keeps its place.
func (p *previewStore) add(user int64, key previewKey, name, seed string, images []game.PNG, order []string) (string, error) {
	// Each new picture is decoded once, here, outside the lock.
	flat := make([]bool, len(images))
	for i, im := range images {
		if len(im.Data) <= game.MaxPreviewPNG {
			flat[i] = oneColor(im.Data)
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	e := p.joinLocked(user, key, seed)
	grown := e.bytes
	for _, im := range images {
		if len(im.Data) > game.MaxPreviewPNG {
			return "", fmt.Errorf("the picture of %s is too large", im.Planet)
		}
		grown += len(im.Data) - len(e.images[im.Planet])
	}
	if grown > maxPreviewBytes {
		return "", errors.New("the preview pictures are too large")
	}
	if e.flat == nil {
		e.flat = map[string]bool{}
	}
	for i, im := range images {
		if _, had := e.images[im.Planet]; !had {
			e.planets = append(e.planets, im.Planet)
		}
		e.images[im.Planet] = im.Data
		e.flat[im.Planet] = flat[i]
	}
	// A planet not in order goes last; the sort is stable, so a nil order changes nothing.
	at := func(pl string) int {
		if i := slices.Index(order, pl); i >= 0 {
			return i
		}
		return len(order)
	}
	slices.SortStableFunc(e.planets, func(a, b string) int { return at(a) - at(b) })
	e.bytes = grown
	return p.keepLocked(user, e, name), nil
}

// addTerritories keeps the territories read for pictures of size pixels, as
// add keeps pictures, and returns the preview's token. Territories of
// settings other than the user's current preview are not kept, and the
// token is blank.
func (p *previewStore) addTerritories(user int64, key previewKey, name, seed string, size int, res territory.Result) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.otherLocked(user, key) {
		return "", nil
	}
	e := p.joinLocked(user, key, seed)
	grown := e.bytes - territoryBytes(e.territories) + territoryBytes(&res)
	if grown > maxPreviewBytes {
		return "", errors.New("the map preview is too large")
	}
	e.territories, e.size, e.bytes = &res, size, grown
	return p.keepLocked(user, e, name), nil
}

// territoriesOf returns the territories the user's preview holds for these
// settings, and keeps the preview another 15 minutes.
func (p *previewStore) territoriesOf(user int64, key previewKey) (territory.Result, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sweepLocked()
	e, ok := p.byUser[user]
	if !ok || e.key.all != key.all || e.territories == nil {
		return territory.Result{}, false
	}
	e.expires = p.now().Add(previewTTL)
	return *e.territories, true
}

// setStarMap keeps the world's star map file with the user's preview under
// token, in place of the one it had; nil removes it. Like the pictures, it
// makes the preview the newest. It is false when the file is not kept: the
// preview is gone, or the file is over maxStarMapBytes or would take the
// preview over maxPreviewBytes.
func (p *previewStore) setStarMap(user int64, token string, svg []byte) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sweepLocked()
	e, ok := p.byUser[user]
	if !ok || e.token != token {
		return false
	}
	grown := e.bytes + len(svg) - len(e.starmap)
	if len(svg) > maxStarMapBytes || grown > maxPreviewBytes {
		svg, grown = nil, e.bytes-len(e.starmap)
	}
	e.starmap, e.bytes = svg, grown
	p.keepLocked(user, e, e.name)
	return svg != nil
}

// territoryBytes is about what a territory result holds in memory: two
// ints a chunk, and a string and a slice header a territory.
func territoryBytes(r *territory.Result) int {
	if r == nil {
		return 0
	}
	n := 0
	for _, t := range r.Territories {
		n += 40 + 16*len(t.Chunks)
	}
	return n
}

// otherLocked is true when the user's current preview is of other settings:
// the person moved on while a run went, so its result must not replace the
// newer preview.
func (p *previewStore) otherLocked(user int64, key previewKey) bool {
	p.sweepLocked()
	e, ok := p.byUser[user]
	return ok && e.key.all != key.all
}

// joinLocked returns the entry new results of these settings go into: a
// copy of the user's current one when its settings are the same, else a
// new one that keeps the pictures, counts and territories of each planet
// whose share of the settings is the same (SPEC 5.6).
func (p *previewStore) joinLocked(user int64, key previewKey, seed string) *previewEntry {
	p.sweepLocked()
	e, ok := p.byUser[user]
	if !ok {
		return &previewEntry{token: newToken(), key: key, seed: seed, images: map[string][]byte{}, flat: map[string]bool{}}
	}
	if e.key.all != key.all {
		n := &previewEntry{token: newToken(), key: key, seed: seed, images: map[string][]byte{}, flat: map[string]bool{}}
		same := func(pl string) bool { return e.key.planet(pl) == key.planet(pl) }
		for _, pl := range e.planets {
			if same(pl) {
				n.planets = append(n.planets, pl)
				n.images[pl] = e.images[pl]
				n.flat[pl] = e.flat[pl]
				n.bytes += len(e.images[pl])
			}
		}
		for pl, r := range e.resources {
			if same(pl) {
				if n.resources == nil {
					n.resources = map[string]*resource.Result{}
				}
				n.resources[pl] = r
				n.bytes += resourceBytes(r)
			}
		}
		if e.territories != nil && same(territoryPlanet) {
			n.territories, n.size = e.territories, e.size
			n.bytes += territoryBytes(e.territories)
		}
		return n
	}
	// entry() hands copies of the stored entry to handlers that read the
	// map and slice after the lock is gone, so they are never written in
	// place. The picture bytes, territories and counts are shared; they never change.
	c := *e
	c.images, c.planets, c.resources = maps.Clone(e.images), slices.Clone(e.planets), maps.Clone(e.resources)
	c.flat = maps.Clone(e.flat)
	return &c
}

// keepLocked makes e the user's preview, the newest, and fits the store to
// its limits. It returns e's token.
func (p *previewStore) keepLocked(user int64, e *previewEntry, name string) string {
	e.name = name
	e.expires = p.now().Add(previewTTL)
	p.dropLocked(user)
	p.byUser[user] = e
	p.order = append(p.order, user)
	p.fitLocked(false)
	return e.token
}

// entry returns a copy of the user's preview under token, if it has not
// expired.
func (p *previewStore) entry(token string, user int64) (previewEntry, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sweepLocked()
	e, ok := p.byUser[user]
	if !ok || e.token != token {
		return previewEntry{}, false
	}
	return *e, true
}

// get returns a planet's picture when the token is the user's and has not
// expired.
func (p *previewStore) get(token string, user int64, planet string) ([]byte, bool) {
	e, ok := p.entry(token, user)
	if !ok {
		return nil, false
	}
	png, ok := e.images[planet]
	return png, ok
}

// oneColor reports whether the planet's picture in the user's preview under
// token is almost all one color, as worked out when it was kept.
func (p *previewStore) oneColor(token string, user int64, planet string) bool {
	e, ok := p.entry(token, user)
	return ok && e.flat[planet]
}

func (p *previewStore) sweepLocked() {
	now := p.now()
	for _, u := range slices.Clone(p.order) {
		if !now.Before(p.byUser[u].expires) {
			p.dropLocked(u)
		}
	}
}

func (p *previewStore) dropLocked(user int64) {
	delete(p.byUser, user)
	p.order = slices.DeleteFunc(p.order, func(u int64) bool { return u == user })
}

func (p *previewStore) totalLocked() int {
	n := p.chartBytesLocked()
	for _, e := range p.byUser {
		n += e.bytes
	}
	return n
}

// addResources keeps the amounts counted on planet, as add keeps pictures,
// and returns the preview's token. A count of settings other than the
// user's current preview is kept only when the planet's share of them is
// the same; otherwise it is not kept, and the token is blank.
func (p *previewStore) addResources(user int64, key previewKey, name, seed, planet string, res resource.Result) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.otherLocked(user, key) {
		if p.byUser[user].key.planet(planet) != key.planet(planet) {
			return "", nil
		}
		// The count fits the newer preview too, so it joins that one.
		key = p.byUser[user].key
	}
	e := p.joinLocked(user, key, seed)
	grown := e.bytes - resourceBytes(e.resources[planet]) + resourceBytes(&res)
	if grown > maxPreviewBytes {
		return "", errors.New("the map preview is too large")
	}
	if e.resources == nil {
		e.resources = map[string]*resource.Result{}
	}
	e.resources[planet], e.bytes = &res, grown
	return p.keepLocked(user, e, name), nil
}

// resourcesOf returns the amounts the user's preview holds for planet with
// these settings, or with any whose share for planet is the same, and keeps
// the preview another 15 minutes.
func (p *previewStore) resourcesOf(user int64, key previewKey, planet string) (resource.Result, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sweepLocked()
	e, ok := p.byUser[user]
	if !ok || e.key.planet(planet) != key.planet(planet) || e.resources[planet] == nil {
		return resource.Result{}, false
	}
	e.expires = p.now().Add(previewTTL)
	return *e.resources[planet], true
}

// countedPlanets are the planets the user's preview holds amounts for with
// these settings, or with any whose share for the planet is the same, so
// their downloads can draw them.
func (p *previewStore) countedPlanets(user int64, key previewKey) map[string]bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sweepLocked()
	e, ok := p.byUser[user]
	if !ok {
		return nil
	}
	out := map[string]bool{}
	for planet, res := range e.resources {
		if res != nil && e.key.planet(planet) == key.planet(planet) {
			out[planet] = true
		}
	}
	return out
}

// resourceBytes is about what a count holds in memory: a patch's numbers
// and name, and a resource's totals and name.
func resourceBytes(r *resource.Result) int {
	if r == nil {
		return 0
	}
	n := len(r.Planet)
	for _, p := range r.Patches {
		n += 96 + len(p.Name)
	}
	for name := range r.Resources {
		n += 64 + len(name)
	}
	for name, f := range r.Fluids {
		n += 64 + len(name)
		for _, c := range f.Controls {
			n += 16 + len(c)
		}
	}
	return n
}

// chartEntry is one kept real-game picture.
type chartEntry struct {
	token string
	user  int64
	key   string
	world string
	png   []byte
}

// addChart keeps a user's real-game picture and returns its token. Only the
// store's size limit evicts one, oldest first (SPEC 5.6).
func (p *previewStore) addChart(user int64, key, world string, png []byte) (string, error) {
	if len(png) > maxPreviewBytes {
		return "", errors.New("the real-game picture is too large")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.charts = slices.DeleteFunc(p.charts, func(c *chartEntry) bool { return c.user == user && c.key == key })
	c := &chartEntry{token: newToken(), user: user, key: key, world: world, png: png}
	p.charts = append(p.charts, c)
	p.fitLocked(true)
	return c.token, nil
}

// chartOf returns the token of the user's real-game picture of key.
func (p *previewStore) chartOf(user int64, key string) (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.charts {
		if c.user == user && c.key == key {
			return c.token, true
		}
	}
	return "", false
}

// chart returns the user's real-game picture under token.
func (p *previewStore) chart(token string, user int64) (chartEntry, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.charts {
		if c.token == token && c.user == user {
			return *c, true
		}
	}
	return chartEntry{}, false
}

// dropCharts drops every real-game picture of a world, once its map is made.
func (p *previewStore) dropCharts(world string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.charts = slices.DeleteFunc(p.charts, func(c *chartEntry) bool { return c.world == world })
}

// chartBytesLocked is what the kept real-game pictures hold.
func (p *previewStore) chartBytesLocked() int {
	n := 0
	for _, c := range p.charts {
		n += len(c.png)
	}
	return n
}

// fitLocked is the store's one eviction rule, run after anything it holds
// grows: at most maxPreviews previews and maxPreviewBytes in all (SPEC 5.6,
// 14.3). Users' previews go first, least recently added first, then the
// real-game pictures, oldest first. The entry just added always stays: the
// newest preview, or with chartAdded the newest real-game picture. Expired
// previews go by previewTTL, in sweepLocked; real-game pictures have no
// time limit.
func (p *previewStore) fitLocked(chartAdded bool) {
	keepPreviews, keepCharts := 1, 0
	if chartAdded {
		keepPreviews, keepCharts = 0, 1
	}
	for len(p.order) > keepPreviews && (len(p.order) > maxPreviews || p.totalLocked() > maxPreviewBytes) {
		p.dropLocked(p.order[0])
	}
	for len(p.charts) > keepCharts && p.totalLocked() > maxPreviewBytes {
		p.charts = p.charts[1:]
	}
}

// startChart marks the user's real-game picture as running; false when one
// already runs, so a second is refused with the busy sentence (SPEC 14.3).
func (p *previewStore) startChart(user int64) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.charting[user] {
		return false
	}
	if p.charting == nil {
		p.charting = map[int64]bool{}
	}
	p.charting[user] = true
	return true
}

// endChart marks the user's real-game picture as done.
func (p *previewStore) endChart(user int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.charting, user)
}
