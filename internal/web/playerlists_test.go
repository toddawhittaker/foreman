package web

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/gamesettings"
	"github.com/toddawhittaker/foreman/internal/world"
)

func (g *gameRig) readList(id, file string) string {
	g.t.Helper()
	b, err := os.ReadFile(filepath.Join(g.worlds.Dirs().Worlds, id, world.ConfigDir, file)) //nolint:gosec // a test temp folder
	if err != nil && !os.IsNotExist(err) {
		g.t.Fatal(err)
	}
	return string(b)
}

func (g *gameRig) snapshotCount(id string) int {
	g.t.Helper()
	snaps, err := g.worlds.Snapshots(id)
	if err != nil {
		g.t.Fatal(err)
	}
	return len(snaps)
}

// With no game running, ban, unban and admin of a player who is not online
// change the world's own list files, each after the settings snapshot and
// with its audit entry; nothing is sent to a game (SPEC 6.2, 8.2, 8.3, 8.14).
func TestOfflinePlayerActionsWriteTheListsWhileStopped(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	g.writeConfig(id, world.ServerAdminListFile, `["Carol"]`)

	// The ban confirmation says the list is written after a snapshot.
	page := g.get(playerPath(id, "ban") + "?name=bob")
	if !strings.Contains(page, `id="act-confirm-ban"`) || !strings.Contains(page, "Take a snapshot of the world&#39;s settings first.") ||
		strings.Contains(page, `id="action-error"`) || strings.Contains(page, "Take no snapshot") {
		t.Fatalf("ban confirmation for a stopped world:\n%s", page)
	}

	steps := []struct {
		action, name, reason string
		file, want           string
		snapshots            int
	}{
		{"promote", "bob", "", world.ServerAdminListFile, `"bob"`, 1},
		{"promote", "BOB", "", world.ServerAdminListFile, `"bob"`, 1}, // already an admin: nothing written
		{"demote", "carol", "", world.ServerAdminListFile, "", 2},
		{"ban", "bob", "griefing", world.ServerBanListFile, `"reason": "griefing"`, 3},
		{"unban", "bob", "", world.ServerBanListFile, "", 4},
	}
	for _, st := range steps {
		form := url.Values{"name": {st.name}, "return": {PathServer}}
		if st.reason != "" {
			form.Set("reason", st.reason)
		}
		g.wantRedirectTo(PathServer, g.post(playerPath(id, st.action), form))
		list := g.readList(id, st.file)
		if st.want != "" && !strings.Contains(list, st.want) {
			t.Errorf("after %s %s, %s is %q, want it to hold %s", st.action, st.name, st.file, list, st.want)
		}
		if st.want == "" && strings.Contains(strings.ToLower(list), strings.ToLower(st.name)) {
			t.Errorf("after %s %s, %s still holds the name: %q", st.action, st.name, st.file, list)
		}
		if n := g.snapshotCount(id); n != st.snapshots {
			t.Errorf("after %s %s: %d snapshots, want %d", st.action, st.name, n, st.snapshots)
		}
	}
	if sent := g.playerCommands(id); len(sent) != 0 {
		t.Errorf("sent %q to a game that is not running", sent)
	}
	var details []string
	for _, e := range g.audit() {
		if e.Action == game.AuditSettingsSave {
			t.Errorf("a player action is audited as a settings save: %q", e.Detail)
		}
		if e.Action == game.AuditPlayer {
			details = append(details, e.Detail)
		}
	}
	// Each entry is the player action, filed and named as a live one is
	// (SPEC 12.9), so the "Player action" filter and its export find it.
	want := []string{
		"server-banlist.json: unban bob", "server-banlist.json: ban bob: griefing",
		"server-adminlist.json: demote carol", "server-adminlist.json: promote bob",
	}
	if strings.Join(details, "|") != strings.Join(want, "|") {
		t.Errorf("player actions audited %q, want %q", details, want)
	}
	if csv := g.get(auditCSVPath() + "?action=" + game.AuditPlayer); !strings.Contains(csv, "ban bob: griefing") {
		t.Errorf("the Player action export lacks the stopped-world ban:\n%s", csv)
	}
	if page := g.get(auditLogPath() + "?action=" + game.AuditPlayer); !strings.Contains(page, "ban bob: griefing") {
		t.Errorf("the Player action filter lacks the stopped-world ban")
	}
	// The last result shows as Done with Undo (DESIGN 8.12).
	if body := g.get(PathServer); !strings.Contains(body, "bob is unbanned from Base.") {
		t.Errorf("the Server page lacks the unban's Done message")
	}
	// Kick needs the player in the game.
	g.wantRedirectTo(PathServer, g.post(playerPath(id, "kick"), url.Values{"name": {"bob"}, "return": {PathServer}}))
	if n := g.snapshotCount(id); n != 4 {
		t.Errorf("a kick of a stopped world took a snapshot")
	}
}

// A list file that cannot be read is not rewritten (SPEC 11.2).
func TestOfflinePlayerActionLeavesABrokenListAlone(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.newWorld("Base", "2.1.24-no-space-age.zip", false)
	g.writeConfig(id, world.ServerBanListFile, `{not json`)
	g.wantRedirectTo(PathServer, g.post(playerPath(id, "ban"), url.Values{"name": {"bob"}, "return": {PathServer}}))
	if got := g.readList(id, world.ServerBanListFile); got != `{not json` {
		t.Errorf("a broken ban list was rewritten: %q", got)
	}
	if g.snapshotCount(id) != 0 {
		t.Error("a refused change took a snapshot")
	}
	if body := g.get(PathServer); !strings.Contains(body, "bob was not changed on Base: the world&#39;s list file cannot be read.") {
		t.Errorf("the Server page does not say why:\n%s", body)
	}
}

// While the game runs, a player who is not online is banned and made admin
// through the game's own commands, which take a name that is not online
// (SPEC 8.2; internal/game/realgame3_offlineplayers_game_test.go).
func TestOfflinePlayerActionsGoToTheRunningGame(t *testing.T) {
	g := newGameRig(t, image21)
	id := g.startRunning()
	g.wantRedirectTo(PathServer, g.post(playerPath(id, "promote"), url.Values{"name": {"dave"}, "return": {PathServer}}))
	g.wantRedirectTo(PathServer, g.post(playerPath(id, "ban"), url.Values{"name": {"erin"}, "reason": {"spam"}, "return": {PathServer}}))
	if sent := g.playerCommands(id); len(sent) != 2 || sent[0] != "/promote dave" || sent[1] != "/ban erin spam" {
		t.Errorf("sent %q", sent)
	}
	if g.snapshotCount(id) != 0 {
		t.Error("a live player action took a snapshot")
	}
}

// The row of a player who is not online offers ban, unban and admin by what
// the lists say, never kick; it offers nothing while no change can reach the
// world, or for a name Foreman would not send (SPEC 8.2, 8.14, 14.9).
func TestOfflinePlayerRows(t *testing.T) {
	save := []game.SavePlayer{{Name: "alice"}, {Name: "bob"}, {Name: "Mary Ann"}, {Name: game.Mask}}
	lists := PlayerLists{
		Admins: map[string]bool{"alice": true}, AdminsKnown: true,
		Banned: map[string]bool{"bob": true}, BansKnown: true,
	}
	p := serverCase(game.StateStopped, withSavePlayers(game.SavePlayersView{State: game.SavePlayersReady, Players: save}))
	p.Lists, p.OfflineActions = lists, true
	html := playersHTML(t, p)
	wantAll(t, "the offline rows", html,
		`id="pa-demote-alice"`, `id="pa-ban-alice"`, `id="pd-alice"`,
		`id="pa-promote-bob"`, `id="pa-unban-bob"`, ">Banned</span>",
		`action="/worlds/base/players/unban"`)
	wantNone(t, "the offline rows", html, `id="pa-unban-alice"`, `id="pa-ban-bob"`, `pa-kick-`, `pd-Mary Ann`, `pd-`+game.Mask)

	// Kick's place is kept before Ban and Unban, so they sit where an online
	// row's Ban does (DESIGN 6, "Controls stay put").
	bob := between(html, `id="pd-bob"`, "</details>")
	slot := `<span class="button button--risky button-slot" aria-hidden="true">Kick</span>`
	if i, j := strings.Index(bob, slot), strings.Index(bob, `id="pa-unban-bob"`); i < 0 || j < i {
		t.Errorf("bob's row keeps no place for Kick before Unban:\n%s", bob)
	}
	p.Lists.WhitelistKept = true
	wantAll(t, "a running game that keeps the whitelist", playersHTML(t, p),
		`<span class="button button--risky button-slot" aria-hidden="true">Add to whitelist</span>`)
	p.Lists.WhitelistKept = false

	p.OfflineActions = false
	wantNone(t, "rows with no way to change them", playersHTML(t, p), `pa-promote-`, `pa-ban-`, `pd-`)

	p.OfflineActions = true
	p.Lists = PlayerLists{Admins: map[string]bool{}, AdminsKnown: true, BansUnreadable: true}
	html = playersHTML(t, p)
	wantAll(t, "an unreadable ban list", html, `id="pa-promote-bob"`, `id="server-players-banlist"`,
		`aria-describedby="server-players-banlist"`, "Foreman cannot read the ban list")
	wantNone(t, "an unreadable ban list", html, `pa-ban-`, `pa-unban-`)

	p.Lists = PlayerLists{AdminsUnreadable: true, Banned: map[string]bool{}, BansKnown: true}
	html = playersHTML(t, p)
	wantAll(t, "an unreadable admin list", html, `id="pa-ban-bob"`, `id="server-players-adminlist"`,
		`aria-describedby="server-players-adminlist"`)
	wantNone(t, "an unreadable admin list", html, `pa-promote-`, `pa-demote-`)
	if gamesettings.ValidateAdminName("Mary Ann") == nil {
		t.Fatal("the test's refused name is accepted")
	}
}
