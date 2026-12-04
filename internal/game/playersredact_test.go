package game

import (
	"context"
	"strings"
	"testing"
)

// SPEC 14.8: a player's name is chosen by the player, so one who names
// themselves after the world's RCON password must not show it on the
// page. Masking only the matching part would still give the secret away
// (its length and the rest of the name), so the whole name is replaced.
func TestPlayersReplacesANameThatHoldsASecret(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Players")
	r.start(id)
	pw, err := r.worlds.RCONPassword(id)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"x" + pw.Reveal() + "y", "carol"} {
		if err := r.game.Join(ContainerName(id), name); err != nil {
			t.Fatal(err)
		}
	}
	var players []Player
	eventually(t, func() bool {
		players, err = r.c.Players(context.Background(), id)
		return err == nil && len(players) == 2
	}, "two players online, got %d", func() any { return len(players) })
	var names []string
	for _, p := range players {
		if strings.Contains(p.Name, pw.Reveal()) {
			t.Fatal("a player's name shows the RCON password")
		}
		names = append(names, p.Name)
	}
	if !strings.Contains(strings.Join(names, " "), "carol") {
		t.Errorf("names %q, want carol kept as she is", names)
	}
	for _, n := range names {
		if n != "carol" && n != Mask {
			t.Errorf("name %q, want the whole name replaced with %s", n, Mask)
		}
	}
}
