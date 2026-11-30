package web

import (
	"fmt"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/world"
)

// willCases are the confirm pages whose two-step tool's preview has no
// parity test of its own: every such page in pageCases, and the states those
// cases leave out.
func willCases() []pageCase {
	run := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	cases := []pageCase{
		{"delete size unknown", "todd", 200, DeletePage{World: world.Summary{ID: "base", Name: "Base", SizeUnknown: true}}},
		{"general trim", "todd", 200, GeneralConfirmPage{Trim: trimCount{Snapshots: 1, Worlds: 1}}},
	}
	for _, p := range []SettingsPreviewPage{
		{WorldID: "base", WorldName: "Base", Banned: []string{"bob"}, WhitelistAdded: []string{"carl"}},
		{WorldID: "base", WorldName: "Base", Running: true, Banned: []string{"bob"}, BansLive: true, WhitelistRemoved: []string{"carl"}, WhitelistLive: true,
			Promote: []string{"dave"}, TidyKept: 3, TidyRemoved: 2},
		{WorldID: "base", WorldName: "Base", Promote: []string{"dave"}, TidyKept: 3},
	} {
		cases = append(cases, pageCase{"settings lists", "todd", 200, p})
	}
	for _, c := range modPageCases() {
		if p, ok := c.page.(ModPlanPage); ok {
			p.RunSnapshot = run
			cases = append(cases, pageCase{c.name + " in a run", c.user, c.status, p})
		}
	}
	for _, c := range pageCases() {
		switch c.page.(type) {
		case DeletePage, DeleteForGoodPage, FavoriteDeletePage, ModPlanPage, UpdatePage, RollbackPage, SettingsPreviewPage, GeneralConfirmPage:
			cases = append(cases, c)
		}
	}
	return cases
}

// SPEC 21.8: each two-step tool's preview says what its UI confirm page
// says, for delete_world, delete_world_for_good, delete_favorite,
// change_mods, update_game_version, rollback_game_version,
// change_game_settings and set_foreman_settings.
func TestWillListsMatchThePage(t *testing.T) {
	pinned := map[string]bool{}
	for _, c := range willCases() {
		if c.status != 200 {
			continue
		}
		var will []string
		switch p := c.page.(type) {
		case DeletePage:
			if !p.Refusal().IsZero() {
				continue
			}
			will = inEnglishAll(p.Will())
		case DeleteForGoodPage:
			will = inEnglishAll(p.Will())
		case FavoriteDeletePage:
			will = inEnglishAll(p.Will())
		case ModPlanPage:
			// The guided Generate's step 2 is a page only the UI shows, and
			// change_mods returns a plan's error instead of a preview.
			if p.InFlow() || !p.Error.IsZero() {
				continue
			}
			will = planWill(p)
		case UpdatePage:
			if !p.Refusal.IsZero() {
				continue
			}
			will = inEnglishAll(p.Will())
		case RollbackPage:
			will = inEnglishAll(p.Will())
		case SettingsPreviewPage:
			if p.Nothing() {
				continue
			}
			will = settingsWill(p)
		case GeneralConfirmPage:
			will = trimWill(p.Trim)
		}
		if len(will) == 0 {
			continue
		}
		pinned[fmt.Sprintf("%T", c.page)] = true
		t.Run(c.name, func(t *testing.T) { wantWill(t, will, pageText(t, c.page)) })
	}
	if len(pinned) != 8 {
		t.Errorf("only these pages had a list to check: %v", pinned)
	}
}
