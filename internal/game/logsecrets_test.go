package game

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/notify"
	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 8.6, 14.8: a known secret that is also a word of a password-setting
// command does not stop the command's new value being masked, in the kept
// log and in the live stream.
func TestRelayedLinesMaskSecretCommandOverlappingASecret(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Overlap")
	r.writeFile(id, filepath.Join(world.ConfigDir, "server-settings.json"), []byte(`{"game_password":"password"}`))
	r.start(id)
	_, ch, stop := r.c.Watch(id)
	defer stop()
	const fresh = "zq-new-secret"
	line := "2026-11-03 10:00:00 [COMMAND] <server> (command): /config set password " + fresh
	r.game.Daemon().EmitLog(r.container(id).ID, docker.Stdout, line)
	const after = "2026-11-03 10:00:01 [CHAT] alice: after"
	r.game.Daemon().EmitLog(r.container(id).ID, docker.Stdout, after)
	for u := range ch {
		if u.Kind != UpdateLine {
			continue
		}
		if strings.Contains(u.Line, fresh) {
			t.Fatalf("relayed %q", u.Line)
		}
		if u.Line == after {
			break
		}
	}
	for _, l := range r.c.Lines(id) {
		if strings.Contains(l, fresh) {
			t.Errorf("kept %q", l)
		}
	}
}

// SPEC 14.8, 8.10, 15.3, 24.9: a player whose name is a world secret is
// named by neither the notifier, the app log nor the readings a scrape is
// made from, and still counts as online. An ordinary player is untouched.
func TestPlayerNamedAsASecretIsRedacted(t *testing.T) {
	var logs lockedBuffer
	r := newRig(t, rigOptions{logs: &logs})
	n := &recNotifier{}
	r.c.SetNotifier(n)
	id := r.newWorld("Secret player")
	const pw = "zq-secret-player"
	r.writeFile(id, filepath.Join(world.ConfigDir, "server-settings.json"), []byte(`{"username":"`+pw+`"}`))
	r.start(id)
	r.waitReading(id)
	for _, p := range []string{pw, "carol"} {
		if err := r.game.Join(ContainerName(id), p); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.game.Leave(ContainerName(id), pw); err != nil {
		t.Fatal(err)
	}
	waitEvents(t, n, notify.Start, notify.PlayerJoin, notify.PlayerJoin, notify.PlayerLeave)
	var names []string
	for _, m := range n.all()[1:] {
		names = append(names, m.Player)
	}
	if want := []string{Mask, "carol", Mask}; !slices.Equal(names, want) {
		t.Errorf("notified players %q, want %q", names, want)
	}
	eventually(t, func() bool { return strings.Count(logs.String(), `msg="player left"`) == 1 }, "the leave log line")
	if strings.Contains(logs.String(), pw) {
		t.Errorf("the app log holds the secret:\n%s", logs.String())
	}
	if err := r.game.Join(ContainerName(id), pw); err != nil {
		t.Fatal(err)
	}
	r.clock.Advance(sampleEvery)
	eventually(t, func() bool { return len(r.c.Status(id).Online) == 2 },
		"a reading with two players online, have %v", func() any { return r.c.Status(id).Online })
	online := r.c.Status(id).Online
	if !slices.Contains(online, "carol") || slices.Contains(online, pw) {
		t.Errorf("online %q, want carol and the secret masked", online)
	}
}
