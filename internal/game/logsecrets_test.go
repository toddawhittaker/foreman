package game

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/notify"
	"github.com/toddawhittaker/foreman/internal/secret"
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
	// A name holding the secret and more text is hidden whole: masking
	// only the secret would show the rest, and with it the secret's length
	// and place (SPEC 14.8).
	fan := pw + "_fan"
	for _, p := range []string{fan, "carol"} {
		if err := r.game.Join(ContainerName(id), p); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.game.Leave(ContainerName(id), fan); err != nil {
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
	if strings.Contains(logs.String(), pw) || strings.Contains(logs.String(), "_fan") {
		t.Errorf("the app log holds the secret:\n%s", logs.String())
	}
	if err := r.game.Join(ContainerName(id), fan); err != nil {
		t.Fatal(err)
	}
	r.clock.Advance(sampleEvery)
	eventually(t, func() bool { return len(r.c.Status(id).Online) == 2 },
		"a reading with two players online, have %v", func() any { return r.c.Status(id).Online })
	online := r.c.Status(id).Online
	if !slices.Contains(online, "carol") || !slices.Contains(online, Mask) {
		t.Errorf("online %q, want carol and the name hidden whole", online)
	}
}

// SPEC 14.8: a player name holding any secret, in whole or in part, is
// replaced whole, so no part of it hints at the secret; other names, and
// empty secrets, change nothing.
func TestSafePlayerName(t *testing.T) {
	secrets := []secret.Secret{secret.New("bob"), secret.New("factorio"), secret.New("")}
	cases := map[string]string{
		"bob":          Mask,
		"bobby":        Mask,
		"factorio_fan": Mask,
		"xfactoriox":   Mask,
		"carol":        "carol",
		"":             "",
	}
	for name, want := range cases {
		if got := SafePlayerName(name, secrets...); got != want {
			t.Errorf("SafePlayerName(%q) = %q, want %q", name, got, want)
		}
	}
	if got := SafePlayerName("bobby"); got != "bobby" {
		t.Errorf("with no secrets: %q", got)
	}
}
