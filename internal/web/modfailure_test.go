package web

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/modportal"
	"github.com/toddawhittaker/foreman/internal/world"
)

// failureSummary is a failure box as its reader meets it: the leading word,
// the message, the fix, the link after it, and the Undo it offers.
func failureSummary(f *Failure, undo *Offer) string {
	if f == nil {
		return "no failure"
	}
	s := fmt.Sprintf("%s: %s | refused %v", english(f.Word()), english(f.Message), f.Refused)
	if f.Fix != nil {
		s += fmt.Sprintf(" | fix %q at %s", english(f.Fix.Label), f.Fix.Path)
	}
	if f.Next != nil {
		s += fmt.Sprintf(" | next %q at %s", english(f.Next.Label), f.Next.Path)
	}
	if f.Undo != "" {
		s += fmt.Sprintf(" | undo %s %q at %s", f.Undo, english(f.UndoLabel), f.UndoPath)
	}
	if undo != nil {
		s += fmt.Sprintf(" | undo %q at %s", english(undo.Label), undo.Path)
	}
	return s
}

// A failed mod change says the same on the Server page, for the active
// world, and on the Mods tab, for any other: the message, the fix and the
// link to the Mods tab. Only the Undo's wording differs (SPEC 9.4, 17.9).
func TestModChangeFailureOnBothPages(t *testing.T) {
	g := newModsRig(t, true)
	id := g.world20("Other")
	srv := g.h.(*Handler).srv
	sum, err := g.worlds.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	download := &game.ModDownloadError{Mod: "fp-bad", Version: "1.0.0", Err: modportal.ErrChecksum}
	for _, c := range []struct {
		name         string
		err          error
		server, mods string
	}{
		{"mods changed", world.ErrModsChanged,
			"Error:: The world's mods changed after the plan was made, so nothing was changed. Open the mods again to see the new plan. | refused true | next \"Open the mods again\" at /worlds/other/mods | undo snap-1 \"Before mod change\" at /worlds/other/snapshots/snap-1/restore?return=%2F",
			"Error:: The world's mods changed after the plan was made, so nothing was changed. Open the mods again to see the new plan. | refused true | next \"Open the mods again\" at /worlds/other/mods | undo \"Undo this mod change\" at /worlds/other/snapshots/snap-1/restore?return=%2Fworlds%2Fother%2Fmods"},
		{"download", download,
			"Error:: fp-bad 1.0.0 did not match the checksum the mod portal publishes, so Foreman did not use it. Nothing was changed, and Other stayed stopped. | refused false | fix \"Try again\" at /worlds/other/mods/plan?kind=install&name=fp-bad | undo snap-1 \"Before mod change\" at /worlds/other/snapshots/snap-1/restore?return=%2F",
			"Error:: fp-bad 1.0.0 did not match the checksum the mod portal publishes, so Foreman did not use it. Nothing was changed, and Other stayed stopped. | refused false | fix \"Try again\" at /worlds/other/mods/plan?kind=install&name=fp-bad | undo \"Undo this mod change\" at /worlds/other/snapshots/snap-1/restore?return=%2Fworlds%2Fother%2Fmods"},
		{"refusal", game.ErrNoModFetcher,
			"Error:: Mod downloads need a factorio.com account, and none is set. Nothing was changed. Enter the account, then try again. | refused true | fix \"Check the factorio.com account\" at /settings/factorio-account?return=%2Fworlds%2Fother%2Fmods%2Fplan%3Fkind%3Dinstall%26name%3Dfp-bad | undo snap-1 \"Before mod change\" at /worlds/other/snapshots/snap-1/restore?return=%2F",
			"Error:: Mod downloads need a factorio.com account, and none is set. Nothing was changed. Enter the account, then try again. | refused true | fix \"Check the factorio.com account\" at /settings/factorio-account?return=%2Fworlds%2Fother%2Fmods%2Fplan%3Fkind%3Dinstall%26name%3Dfp-bad | undo \"Undo this mod change\" at /worlds/other/snapshots/snap-1/restore?return=%2Fworlds%2Fother%2Fmods"},
		{"refusal without a retry", game.ErrNoModFetcher,
			"Error:: Mod downloads need a factorio.com account, and none is set. Nothing was changed. Enter the account, then try again. | refused true | fix \"Check the factorio.com account\" at /settings/factorio-account?return=%2F | undo snap-1 \"Before mod change\" at /worlds/other/snapshots/snap-1/restore?return=%2F",
			"Error:: Mod downloads need a factorio.com account, and none is set. Nothing was changed. Enter the account, then try again. | refused true | fix \"Check the factorio.com account\" at /settings/factorio-account?return=%2Fworlds%2Fother%2Fmods | undo \"Undo this mod change\" at /worlds/other/snapshots/snap-1/restore?return=%2Fworlds%2Fother%2Fmods"},
	} {
		t.Run(c.name, func(t *testing.T) {
			res := actionResult{Action: game.AuditMods, Err: c.err, Undo: "snap-1", Mods: modResult{Retry: "/worlds/" + id + "/mods/plan?kind=install&name=fp-bad"}}
			if c.name == "refusal without a retry" {
				res.Mods.Retry = ""
			}
			sp := serverCase(game.StateStopped, func(p *ServerPage) {
				p.World, p.Admin = sum, true
				p.World.Active = true
				p.Result, p.HaveResult = res, true
			})
			mp := ModsPage{World: sum}
			mp.World.Active = false
			srv.modsOutcome(&mp, res, true, false)
			if got := failureSummary(sp.Failure(), nil); got != c.server {
				t.Errorf("Server page:\n got %s\nwant %s", got, c.server)
			}
			if got := failureSummary(mp.Failure, mp.Undo); got != c.mods {
				t.Errorf("Mods tab:\n got %s\nwant %s", got, c.mods)
			}
			// Both pages draw the box with its Undo.
			for _, w := range []struct{ page, html, want string }{
				{"Server page", controlHTML(t, sp), "Before mod change"},
				{"Mods tab", pageHTML(t, mp), "Undo this mod change"},
			} {
				if !strings.Contains(w.html, "Nothing was changed") && !strings.Contains(w.html, "nothing was changed") || !strings.Contains(w.html, w.want) {
					t.Errorf("the %s lacks the failure or %q:\n%s", w.page, w.want, w.html)
				}
			}
		})
	}
}
