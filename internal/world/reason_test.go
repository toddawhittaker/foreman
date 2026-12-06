package world

import (
	"encoding/json"
	"strings"
	"testing"
)

// The reason codes and labels are stored in each snapshot's manifest, so
// their text never changes (SPEC 6.7).
func TestReasonsAndLabelsKeepTheirText(t *testing.T) {
	for got, want := range map[Reason]string{
		ReasonManual: "manual", ReasonBeforeDelete: "before-delete", ReasonBeforeRestore: "before-restore",
		ReasonSwitch: "switch", ReasonSettings: "settings", ReasonMods: "mods",
		ReasonAutosaves: "autosaves", ReasonGameUpdate: "game-update", ReasonSaveDelete: "save-delete",
	} {
		if string(got) != want {
			t.Errorf("reason %q, want %q", got, want)
		}
	}
	for got, want := range map[string]string{
		LabelBeforeRestore: "Before restore", LabelBeforeDelete: "Before delete", LabelBeforeSwitch: "Before switch",
		LabelBeforeSettings: "Before settings change", LabelBeforeMods: "Before mod change",
		LabelBeforeAutosaves: "Before autosave tidy", LabelBeforeUpdate: "Before update",
		LabelBeforeSaveDelete: "Before save delete",
	} {
		if got != want {
			t.Errorf("label %q, want %q", got, want)
		}
	}
}

// A manifest's reason reads and writes as the plain string it always was.
func TestManifestReasonIsAPlainString(t *testing.T) {
	var m Manifest
	if err := json.Unmarshal([]byte(`{"label":"Before mod change","reason":"mods"}`), &m); err != nil {
		t.Fatal(err)
	}
	if m.Reason != ReasonMods {
		t.Errorf("reason %q", m.Reason)
	}
	b, _ := json.Marshal(m)
	if !strings.Contains(string(b), `"reason":"mods"`) {
		t.Errorf("manifest %s", b)
	}
}
