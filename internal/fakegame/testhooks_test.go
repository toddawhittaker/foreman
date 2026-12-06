package fakegame_test

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/fakegame"
	"github.com/toddawhittaker/foreman/internal/game/crashreasons"
)

// A mod crash in a running game logs the control-stage error the real game
// logs, which the crash catalogue names a mod's error, with the mod's
// title; the game exits 1 and Docker's restart policy starts it again.
func TestModCrashLogsTheModsErrorAndExits(t *testing.T) {
	r := newRig(t, fakegame.Config{})
	id := r.start("foreman-w1", image21, "unless-stopped")
	if rec := hook(t, r.game.HookHandler(), "POST", "/mod-crash", `{"name":"foreman-w1","mod":"fake-planet","title":"Fake Planet"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("mod-crash = %d %s", rec.Code, rec.Body)
	}
	if c := r.inspect(id); c.State.ExitCode != 1 || c.State.OOMKilled {
		t.Errorf("after the mod crash: %+v", c.State)
	}
	eventually(t, "restart", func() bool { return r.inspect(id).RestartCount == 1 && r.status(id) == "running" })

	seconds := regexp.MustCompile(`^\s*\d+\.\d+ `)
	var named []string
	for _, line := range strings.Split(r.log(id), "\n") {
		line = seconds.ReplaceAllString(line, "")
		if crashreasons.Line(line) == crashreasons.ModError {
			named = append(named, line)
		}
	}
	if len(named) != 2 || !strings.Contains(named[1], "The mod Fake Planet (1.0.0) caused a non-recoverable error.") {
		t.Errorf("lines naming a mod's error: %q", named)
	}
	if !strings.Contains(r.log(id), "Error while running event fake-planet::on_nth_tick(60)") {
		t.Error("the log does not name the mod's event")
	}
}

// With no title the mod's name stands in; a crash needs a mod and a game
// that is running, and a name or title that would break the game's line is
// refused.
func TestModCrashRefusals(t *testing.T) {
	r := newRig(t, fakegame.Config{})
	h := r.game.HookHandler()
	for _, body := range []string{
		`{"name":"foreman-w1","mod":"fake-planet"}`, // nothing runs yet
		`{"name":"foreman-w1"}`,
		`{"name":"foreman-w1","mod":"a(b)"}`,
		`{"name":"foreman-w1","mod":"m","title":"two\nlines"}`,
	} {
		if rec := hook(t, h, "POST", "/mod-crash", body); rec.Code != http.StatusBadRequest {
			t.Errorf("mod-crash %s = %d, want 400", body, rec.Code)
		}
	}
	id := r.start("foreman-w1", image21, "no")
	if err := r.game.ModCrash("foreman-w1", "fake-planet", ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.log(id), "The mod fake-planet (1.0.0) caused a non-recoverable error.") {
		t.Errorf("the name does not stand in for the title:\n%s", r.log(id))
	}
}

// The self container takes the address it is given, so a test can put the
// browser's 127.0.0.1 inside the game network's range (SPEC 12.6); without
// one it keeps SelfAddress, outside the tests' trusted proxies.
func TestSelfAddress(t *testing.T) {
	r := newRig(t, fakegame.Config{SelfNetwork: "foreman-games", SelfAddress: "127.0.0.2/8"})
	hostname, _ := os.Hostname()
	self, err := r.docker.InspectContainer(context.Background(), docker.SelfID(docker.MountinfoPath, hostname))
	if err != nil {
		t.Fatal(err)
	}
	if n := self.Networks["foreman-games"]; n.IPAddress != "127.0.0.2" || n.IPPrefixLen != 8 {
		t.Errorf("self network = %+v", n)
	}

	for name, cfg := range map[string]fakegame.Config{
		"no self network":  {SelfAddress: "127.0.0.2/8"},
		"no prefix length": {SelfNetwork: "foreman-games", SelfAddress: "127.0.0.2"},
		"not an address":   {SelfNetwork: "foreman-games", SelfAddress: "here/8"},
	} {
		if g, err := fakegame.Start(cfg); err == nil {
			g.Close()
			t.Errorf("%s: Start accepted %+v", name, cfg)
		}
	}
}

// The hooks are the fake's alone: the Foreman program never links the fake
// Docker host or its hooks, so no production build can reach them.
func TestForemanDoesNotLinkTheFake(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "github.com/toddawhittaker/foreman/cmd/foreman").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range strings.Fields(string(out)) {
		if strings.HasSuffix(pkg, "/internal/fakegame") || strings.Contains(pkg, "/cmd/fake") {
			t.Errorf("cmd/foreman links %s", pkg)
		}
	}
}
