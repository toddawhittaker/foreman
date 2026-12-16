package web

import (
	"net/http"

	"github.com/toddawhittaker/foreman/internal/mapgen"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// previewCarrier is step 4's page holding a preview's answer, for the
// fragments that answer the page's requests and for its whole page without
// script (SPEC 5.6).
func previewCarrier(in previewInput, view *PreviewView) NewMapPage {
	p := NewMapPage{World: in.sum, Form: newMapForm(in.sum, in.f.MapForm), CanPreview: true, Preview: view}
	if in.catErr != nil {
		p.Builtin, p.BuiltinFixes, p.BuiltinFailed = builtinFailure(in.installed, in.sum.ID, in.catErr)
	}
	return p
}

// previewPage is a preview's whole page, for a browser without script: step
// 3 with the pictures under its form (SPEC 5.6). It carries what the
// scripted page keeps around its preview: the step bar's (none) and the
// note on controls the world's mods no longer add.
func (s *server) previewPage(w http.ResponseWriter, r *http.Request, u store.User, status int, in previewInput, view *PreviewView) {
	p := previewCarrier(in, view)
	p.NoModSettings = s.noModSettings(in.sum.ID)
	c, err := s.worlds.ReadConfig(in.sum.ID, world.MapGenSettingsFile)
	if err != nil {
		// The note is a hint; the preview stands without it.
		s.log.Warn("read the world's map settings for a map preview", "world", in.sum.ID, "error", err)
	} else {
		p.Gone = mapgen.StaleControls(c.Data, in.f.cat)
	}
	s.page(w, r, status, u.Username, p)
}

// PullPath is the world's game image download, which a preview refused for
// the image's lack offers (SPEC 5.6).
func (p NewMapPage) PullPath() string { return worldURL(PathGamePull, p.World.ID) }
