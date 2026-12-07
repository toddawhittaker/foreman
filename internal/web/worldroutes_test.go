package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/toddawhittaker/foreman/internal/fakegame"
	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/mapgen"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/world"
)

// Each world URL the pages build reaches the route its handler is
// registered on: the builder and the pattern cannot drift apart unseen
// (SPEC 5, 7). A new world URL gets a row here.
func TestWorldURLsRouteToTheirPatterns(t *testing.T) {
	fake := fakegame.New(t, fakegame.Config{Images: []string{image21}})
	hn := newHarnessWith(t, nil, func(worlds *world.Manager, st *store.Store) *game.Controller {
		ctrl, _ := startController(t, fake.Host(), worlds, st, &syncBuffer{})
		return ctrl
	})
	mux := hn.h.(*Handler).srv.mux
	const id = "some-world"
	w := world.Summary{ID: id}
	for _, c := range []struct {
		method, url, pattern string
	}{
		{"GET", worldPath(id), PathWorld},
		{"POST", WorldPage{World: w}.RenamePath(), PathWorldRename},
		{"POST", WorldPage{World: w}.ArchivePath(), PathWorldArchive},
		{"POST", unarchivePath(id), PathWorldUnarchive},
		{"GET", deletePath(id), PathWorldDelete},
		{"POST", deletePath(id), PathWorldDelete},
		{"GET", savesPath(id), patternSaves},
		{"POST", savesPath(id), patternSaves},
		{"POST", loadSavePath(id), patternLoadSave},
		{"GET", saveHref(id, "base.zip"), patternSave},
		{"GET", WorldPage{World: w}.SnapshotsPath(), PathWorldSnapshots},
		{"GET", snapshotsPath(id), PathWorldSnapshots},
		{"POST", ServerPage{World: w}.StartPath(), PathGameStart},
		{"GET", ServerPage{World: w}.StopPath(), PathGameStop},
		{"GET", ServerPage{World: w}.RestartPath(), PathGameRestart},
		{"GET", ServerPage{World: w}.ForceStopPath(), PathGameForce},
		{"POST", ForceStopPage{World: w}.Path(), PathGameForce},
		{"POST", StopPage{World: w}.Path(), PathGameStop},
		{"POST", StopPage{World: w, Restart: true}.Path(), PathGameRestart},
		{"POST", ServerPage{World: w}.PullPath(), PathGamePull},
		{"POST", ServerPage{World: w}.SnapshotPath(), PathGameSnapshot},
		{"POST", ServerPage{World: w}.DismissPath(), PathGameDismiss},
		{"POST", worldURL(PathGameCancel, id), PathGameCancel},
		{"GET", gameEventsURL(id, game.StateStopped, nil), PathGameEvents},
		{"GET", switchPath(id), PathGameSwitch},
		{"GET", updatePath(id), PathGameUpdate},
		{"GET", UpdatePage{World: w}.Path(), PathGameUpdate},
		{"GET", WorldPage{World: w}.UpdatePath(), PathGameUpdate},
		{"GET", rollbackPath(id), PathGameRollback},
		{"GET", releasesPath(id), PathWorldReleases},
		{"GET", SettingsPage{WorldID: id}.RestartPath(), PathGameRestart},
		{"GET", SettingsPreviewPage{WorldID: id}.RestartPath(), PathGameRestart},
		{"GET", settingsPath(id), PathSettings},
		{"POST", settingsConfirmPath(id), PathSettingsConfirm},
		{"POST", settingsWhitelistPath(id), PathSettingsWhitelist},
		{"GET", ClonePage{World: w}.Path(), PathClone},
		{"GET", WorldPage{World: w}.ClonePath(), PathClone},
		{"POST", consolePath(id, ""), PathConsoleSend},
		{"GET", consolePath(id, "/events"), PathConsoleEvents},
		{"GET", consolePath(id, "/log"), PathConsoleLog},
		{"POST", chatPath(id, ""), PathChatSend},
		{"GET", chatPath(id, "/events"), PathChatEvents},
		{"GET", playerPath(id, "kick"), PathPlayerAction},
		{"GET", playersPath(id), PathWorldPlayers},
		{"POST", playersReadPath(id), PathWorldPlayersRead},
		{"GET", modsPath(id), PathWorldMods},
		{"GET", modSettingsEditPath(id), PathModSettingsEdit},
		{"GET", newMapPath(id), PathNewMap},
		{"GET", flowModSettingsPath(id), PathFlowModSettings},
		{"GET", factoryMapPath(id), pathFactoryMap},
		{"POST", WorldPage{World: w}.ExportPath(), pathWorldExport},
		{"GET", ModsPage{World: w}.StatusPath(), PathModStatus},
		{"GET", ModsPage{World: w}.SearchPath(), PathModSearch},
		{"POST", ModsPage{World: w}.UploadPath(), PathModUpload},
		{"POST", ModsPage{World: w}.SettingsPath(), PathModSettings},
		{"GET", ModsPage{World: w}.SettingsPath(), PathModSettings},
		{"GET", ModsPage{World: w}.SyncPath(), PathModPlan},
		{"GET", kindPlanPath(id, "install", "x"), PathModPlan},
		{"POST", ModPlanPage{World: w}.Path(), PathModPlan},
		{"POST", ModPlanPage{World: w}.RedrawPath(), PathModPlanRedraw},
		{"POST", ModPlanPage{World: w}.UploadPath(), PathModUpload},
		{"POST", PlanPanel{World: w}.ChangePath(), PathModPlanMods},
		{"POST", PlanPanel{World: w}.ClearPath(), PathModPlanClear},
		{"POST", goneUpdatePath(id), PathModPlan + "/gone"},
		{"GET", ModSettingsPage{World: w}.Path(), PathModSettingsEdit},
		{"GET", ModSettingsPage{World: w}.FormPath(), PathModSettingsForm},
		{"POST", ModSettingsPage{World: w}.FormPath(), PathModSettingsForm},
		{"GET", deleteForGoodPath(id), PathDeleteForGood},
		{"POST", deleteForGoodPath(id), PathDeleteForGood},
		{"GET", starMapIcons{world: id}.icon(mapgen.Location{Name: "muluna", HasIcon: true}), PathModIcon},
	} {
		u, err := url.Parse(c.url)
		if err != nil {
			t.Fatalf("%s: %v", c.url, err)
		}
		r := httptest.NewRequest(c.method, u.Path, nil)
		_, got := mux.Handler(r)
		if want := c.method + " " + c.pattern; got != want {
			t.Errorf("%s %s routes to %q, want %q", c.method, c.url, got, want)
		}
	}
	// A URL with no route still finds none.
	if _, got := mux.Handler(httptest.NewRequest(http.MethodGet, worldPath(id)+"/no-such-page", nil)); got != "/" {
		t.Errorf("an unknown world page routes to %q", got)
	}
}

// Each favorite URL the pages build reaches its route, as above.
func TestFavoriteURLsRouteToTheirPatterns(t *testing.T) {
	hn, _ := newFavoritesHarness(t)
	mux := hn.h.(*Handler).srv.mux
	row := FavoriteRow{world.Favorite{ID: "fav"}}
	for _, c := range []struct {
		method, url, pattern string
	}{
		{"POST", favoriteMakePath("some-world"), PathWorlds + "/{id}/favorite"},
		{"GET", row.DeletePath(), PathFavoriteDelete},
		{"POST", row.DeletePath(), PathFavoriteDelete},
		{"GET", row.ExportPath(), PathFavoriteExport},
		{"POST", row.RenamePath(), PathFavoriteRename},
	} {
		_, got := mux.Handler(httptest.NewRequest(c.method, c.url, nil))
		if want := c.method + " " + c.pattern; got != want {
			t.Errorf("%s %s routes to %q, want %q", c.method, c.url, got, want)
		}
	}
}

// gamePath is a world's action URL by the action's last segment, for tests
// that post to many; the product builds each from its pattern.
func gamePath(id, action string) string { return worldPath(id) + "/" + action }
