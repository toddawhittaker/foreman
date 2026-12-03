package game

import (
	"context"
	"strings"
	"testing"
)

// SPEC 8.4, 14.8: a console reply that prints a command setting a secret,
// as Lua can, shows the secret masked, as the log does.
func TestConsoleReplyMasksASecretSettingCommand(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Console")
	r.start(id)
	const newPW = "fresh-game-pw" //nolint:gosec // a test value to look for
	// The printed text spans lines, as a reply can.
	command := "/sc rcon.print(\"ok\nconfig set password " + newPW + "\ndone\")"
	var reply string
	for range 2 { // the game asks for the first Lua command to be repeated
		var err error
		if _, reply, err = r.c.Console(context.Background(), id, admin, command, "/sc …"); err != nil {
			t.Fatal(err)
		}
	}
	if strings.Contains(reply, newPW) {
		t.Fatal("the console reply shows the password the command printed")
	}
	if want := "ok\nconfig set password " + Mask + "\ndone"; !strings.Contains(reply, want) {
		t.Errorf("reply %q, want %q in it", reply, want)
	}
}
