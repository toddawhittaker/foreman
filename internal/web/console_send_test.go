package web

import (
	"html"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
)

// SPEC 8.4, 14.8, 21.8: a command whose reply would print a password gets
// the mask for its reply, whether the Console page or the MCP tool sent it,
// and neither shows a secret.
func TestConsoleSendMasksAPasswordReplyFromPageAndTool(t *testing.T) {
	g, cs, id := liveRig(t)
	rconPW, gamePW := g.secrets(id)
	const command = "/config get password"

	rep := g.post(consoleSendPath(id), url.Values{"command": {command}})
	if rep.StatusCode != http.StatusSeeOther {
		t.Fatalf("page send: %d\n%s", rep.StatusCode, rep.body)
	}
	page := g.get(PathConsole)
	if !strings.Contains(page, `<pre lang="en">`+game.Mask+`</pre>`) {
		t.Errorf("the page does not show the masked reply:\n%s", page)
	}

	_, res, out := confirmCall(t, cs, "run_console_command", map[string]any{"world_id": id, "command": command})
	if res.IsError || out["untrusted_reply"] != game.Mask {
		t.Errorf("tool reply: %s %s", resultText(res), asJSON(out))
	}
	if n := strings.Count(g.get(PathConsole), `<pre lang="en">`+game.Mask+`</pre>`); n != 2 {
		t.Errorf("the history shows %d masked replies, want 2", n)
	}
	for _, text := range []string{page, g.get(PathConsole), asJSON(out), resultText(res)} {
		for _, secret := range []string{rconPW, gamePW} {
			if strings.Contains(text, secret) {
				t.Errorf("a secret reached a result or page: %q", secret)
			}
		}
	}
}

// SPEC 8.4, 21.8: the page and the tool word a stopped game and an
// unreachable RCON the same.
func TestConsoleSendWordsFailuresTheSameForPageAndTool(t *testing.T) {
	g, cs, id := liveRig(t)
	args := map[string]any{"world_id": id, "command": "/players online"}

	unreachable := inEnglish(i18n.M("server.console.unreachable"))
	g.fake.SetRCONRefuse(game.ContainerName(id), true)
	rep := g.post(consoleSendPath(id), url.Values{"command": {"/players online"}})
	if rep.StatusCode != http.StatusConflict || !strings.Contains(html.UnescapeString(rep.body), unreachable) {
		t.Errorf("page, RCON unreachable: %d\n%s", rep.StatusCode, rep.body)
	}
	_, res, _ := confirmCall(t, cs, "run_console_command", args)
	if !res.IsError || resultText(res) != unreachable {
		t.Errorf("tool, RCON unreachable: %q, want %q", resultText(res), unreachable)
	}

	notRunning := inEnglish(i18n.M("server.console.not_running"))
	other := g.newWorld("Second", "2.1.24-no-space-age.zip", false)
	rep = g.post(consoleSendPath(other), url.Values{"command": {"/players online"}})
	if rep.StatusCode != http.StatusConflict || !strings.Contains(html.UnescapeString(rep.body), notRunning) {
		t.Errorf("page, not running: %d\n%s", rep.StatusCode, rep.body)
	}
	res, _ = call(t, cs, "run_console_command", map[string]any{"world_id": other, "command": "/players online"})
	if !res.IsError || resultText(res) != notRunning {
		t.Errorf("tool, not running: %q, want %q", resultText(res), notRunning)
	}
}
