package web

import (
	"net/url"
	"testing"
)

// SPEC 5.6: Custom is a preset and then changes, so choosing a preset over
// changed settings starts from that preset's full settings, its map
// settings (evolution, pollution) included, and replaces the changes;
// the page's Undo brings them back by posting them under the preset they
// were made from, which keeps them.
func TestAPresetChosenOverChangesFillsItsMapSettings(t *testing.T) {
	hn := newGenerateHarness(t, nil)
	c := hn.signIn()
	hn.withActive("2.0.77")
	edited := pagePresetValues(t, hn, c, "2.0.77", "default")
	edited.Set("ms.enemy_evolution.time_factor", "55")
	edited.Set("ms.pollution.ageing", "3")
	edited.Set("mg.start", "300")

	chosen := url.Values{}
	for k, vs := range edited {
		chosen[k] = append([]string(nil), vs...)
	}
	chosen.Set("preset", "death-world")
	v := pageValues(t, hn.postLong(refreshPath(t, hn, c, "2.0.77"), chosen, c).Body.String())
	preset := pagePresetValues(t, hn, c, "2.0.77", "death-world")
	for _, field := range []string{"ms.enemy_evolution.time_factor", "ms.pollution.ageing", "mg.start"} {
		if got, want := v.Get(field), preset.Get(field); got != want || want == edited.Get(field) {
			t.Errorf("after choosing Death world, %s is %q, want the preset's %q", field, got, want)
		}
	}
	if got := v.Get("filled_from"); got != "death-world" {
		t.Errorf("filled from %q", got)
	}
	// The Undo posts the changes under the preset they were made from.
	v = pageValues(t, hn.postLong(refreshPath(t, hn, c, "2.0.77"), edited, c).Body.String())
	for field, want := range map[string]string{"ms.enemy_evolution.time_factor": "55", "ms.pollution.ageing": "3", "mg.start": "300", "preset": "default"} {
		if got := v.Get(field); got != want {
			t.Errorf("after the Undo, %s is %q, want the change %q", field, got, want)
		}
	}
}
