package web

import (
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/world"
)

// Step 3 sends the map settings alone, so its form carries no mode field,
// and the form's own error is named for what it is, the map form's (SPEC 5.6).
func TestNewMapFormHasNoModeField(t *testing.T) {
	r := newTestRenderer(t)
	f := generateCase(func(f *GenerateForm) { f.FormError = i18n.M("worlds.generate.error.settings") })
	_, body := renderIn(t, r, pageCase{"new map", "todd", 400, NewMapPage{World: world.Summary{ID: "w1", Name: "W", Unfinished: true},
		Form: NewMapForm{MapForm: f.MapForm, ID: "w1", Name: "W", Version: "2.0.77"}}}, i18n.English)
	if strings.Contains(body, `name="mode"`) {
		t.Error(`step 3 still has a mode field`)
	}
	if !strings.Contains(body, `<p class="error" id="map-form-error" tabindex="-1">`) || !strings.Contains(body, `href="#map-form-error"`) {
		t.Error("the map form's error is not map-form-error, or the summary does not lead to it")
	}
}
