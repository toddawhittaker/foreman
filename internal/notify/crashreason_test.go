package notify

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/game/crashreasons"
	"github.com/toddawhittaker/foreman/internal/i18n"
)

// SPEC 8.7, 8.10: a crash and a crash loop say the reason in plain words,
// with the mods the sender matched to the world's; an unknown reason keeps
// the plain message.
func TestCrashTextSaysTheReason(t *testing.T) {
	w := World{ID: "w", Name: "Main base"}
	cases := []struct {
		m    Message
		want string
	}{
		{Message{Event: Crash, World: w, Reason: crashreasons.ModError, Mod: "fmbrokenlua"}, "Main base: the server crashed: the mod fmbrokenlua stopped the game."},
		{Message{Event: Crash, World: w, Reason: crashreasons.ModError}, "Main base: the server crashed: a mod stopped the game."},
		{Message{Event: Crash, World: w, Reason: crashreasons.ModConflict, Mod: "fmexcl", OtherMod: "fmneeder"}, "Main base: the server crashed: the mod fmexcl cannot run with fmneeder."},
		{Message{Event: Crash, World: w, Reason: crashreasons.ModConflict, Mod: "fmremover"}, "Main base: the server crashed: the mod fmremover removed something another mod needs."},
		{Message{Event: Crash, World: w, Reason: crashreasons.ModConflict, Mod: "Exclusive", OtherUnnamed: true}, "Main base: the server crashed: the mod Exclusive cannot run with another mod."},
		{Message{Event: CrashLoop, World: w, Reason: crashreasons.ModConflict}, "Main base: the server keeps crashing, so Foreman stopped it: two mods clash. Start it again by hand."},
		{Message{Event: Crash, World: w, Reason: crashreasons.ModMissingDependency}, "Main base: the server crashed: a mod needs another mod that is not installed."},
		{Message{Event: Crash, World: w, Reason: crashreasons.ModsForOtherVersion}, "Main base: the server crashed: some mods were made for another version of Factorio."},
		{Message{Event: Crash, World: w, Reason: crashreasons.OutOfMemory}, "Main base: the server crashed: the game ran out of memory."},
		{Message{Event: Crash, World: w, Reason: crashreasons.PortInUse}, "Main base: the server crashed: another program on the host uses the game's port."},
		{Message{Event: Crash, World: w}, "Main base: the server crashed."},
		{Message{Event: Crash, World: w, Reason: "some-later-reason"}, "Main base: the server crashed."},
	}
	for _, tc := range cases {
		if got := Text(i18n.English, tc.m, plain); got != tc.want {
			t.Errorf("%s %s: %q, want %q", tc.m.Event, tc.m.Reason, got, tc.want)
		}
		for _, l := range i18n.Languages {
			if got := Text(l.Tag, tc.m, plain); strings.Contains(got, "notify.") || tc.m.Mod != "" && !strings.Contains(got, tc.m.Mod) {
				t.Errorf("%s: %q", l.Tag, got)
			}
		}
	}
}

// SPEC 8.7, 8.10: every reason the catalogue names, and the two Foreman
// knows from elsewhere, has its plain words in every language, with a mod
// named and without.
func TestEveryCrashReasonHasWords(t *testing.T) {
	ids := []string{crashreasons.OutOfMemory, crashreasons.ModsForOtherVersion}
	for _, e := range crashreasons.Entries() {
		ids = append(ids, e.ID)
	}
	for _, id := range ids {
		for _, m := range []Message{
			{Reason: id},
			{Reason: id, Mod: "Some Mod"},
			{Reason: id, Mod: "Some Mod", OtherMod: "Other Mod"},
			{Reason: id, Mod: "Some Mod", OtherUnnamed: true},
		} {
			for _, l := range i18n.Languages {
				if got := crashReason(l.Tag, m, plain); got == "" || strings.Contains(got, "notify.") {
					t.Errorf("%s %+v, %s: %q", id, m, l.Tag, got)
				}
			}
		}
	}
}

// SPEC 8.11: a mod's name is escaped like any other name in a Discord
// message, so it cannot format it or ping anyone.
func TestCrashReasonDiscordEscapes(t *testing.T) {
	r, err := build(Discord, "", i18n.English, Message{Event: Crash, World: World{Name: "w"}, Reason: crashreasons.ModError, Mod: "@everyone_*x*"})
	if err != nil {
		t.Fatal(err)
	}
	var body discordBody
	if err := json.Unmarshal(r.body, &body); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body.Content, `\@everyone\_\*x\*`) {
		t.Errorf("content %q", body.Content)
	}
}
