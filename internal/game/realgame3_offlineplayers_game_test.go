//go:build game

package game

// Player actions on a name that is not online, on the real game (SPEC 8.2,
// 8.14): ban, unban, promote and demote each take a name the game does not
// list as online, and the game writes its own list file; kick refuses one.
// No game client can join, so a player who is in the save but offline is
// not observed; a name the game has never seen is the case it can show.
// Run by `make test-game`, never by `make verify`.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/world"
)

func TestRealGameOfflinePlayerActions(t *testing.T) {
	only := os.Getenv("FOREMAN_TEST_GAME_TAG")
	e := newGameEnv(t)
	for _, g := range gameTags {
		if only != "" && only != g.tag {
			continue
		}
		t.Run("v"+g.tag, func(t *testing.T) {
			e.requireImage(t, ImageRef(g.version))
			e.runOfflinePlayers(t, g.tag, g.fixture, g.version)
		})
	}
}

func (e *gameEnv) runOfflinePlayers(t *testing.T, tag, fixture, version string) {
	ctx := context.Background()
	c, _ := e.controller(t)
	id := e.newWorld(t, tag, version, "offline-players", fixture, map[string]time.Duration{"base.zip": time.Hour})
	if err := c.Start(ctx, id, admin, StartOptions{}); err != nil {
		t.Fatalf("start: %v\nlog:\n%s", err, strings.Join(logLines(c, id), "\n"))
	}
	defer func() {
		if err := c.Stop(ctx, id, admin, StopOptions{Countdown: time.Second}); err != nil {
			t.Errorf("stop: %v", err)
		}
	}()
	list := func(name string) string {
		b, err := os.ReadFile(filepath.Join(e.worldDir(id), world.ConfigDir, name)) //nolint:gosec // the test's own world
		if err != nil {
			return ""
		}
		return string(b)
	}
	const name = "offline-bob"
	for _, step := range []struct {
		action PlayerAction
		reason string
		file   string
		listed bool
	}{
		{PlayerBan, "griefing", world.ServerBanListFile, true},
		{PlayerUnban, "", world.ServerBanListFile, false},
		{PlayerPromote, "", world.ServerAdminListFile, true},
		{PlayerDemote, "", world.ServerAdminListFile, false},
	} {
		reply, err := c.Player(ctx, id, admin, step.action, name, step.reason)
		t.Logf("%s %s: reply %q, error %v", step.action, name, reply, err)
		if err != nil {
			t.Errorf("%s of a name that is not online: %v", step.action, err)
			continue
		}
		if got := strings.Contains(list(step.file), name); got != step.listed {
			t.Errorf("after %s, %s lists %s: %v, want %v\n%s", step.action, step.file, name, got, step.listed, list(step.file))
		}
	}
	_, err := c.Player(ctx, id, admin, PlayerKick, name, "")
	if refused, ok := errors.AsType[*PlayerRefusedError](err); !ok {
		t.Errorf("kick of a name that is not online: %v, want the game's refusal", err)
	} else {
		t.Logf("kick %s: refused %q", name, refused.Reply)
	}
}
