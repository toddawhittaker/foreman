package fakegame_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/docker"
	"github.com/toddawhittaker/foreman/internal/fakegame"
)

func hook(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestHookProtocol(t *testing.T) {
	r := newRig(t, fakegame.Config{})
	h := r.game.HookHandler()
	id := r.start("foreman-w1", image21, "unless-stopped")

	for _, call := range []struct{ path, body string }{
		{"/join", `{"name":"foreman-w1","player":"alice"}`},
		{"/rcon-refuse", `{"name":"foreman-w1","on":true}`},
		{"/rcon-refuse", `{"name":"foreman-w1","on":false}`},
		{"/save-hangs", `{"name":"foreman-w1","on":true}`},
		{"/image", `{"ref":"example/other:1","on":true}`},
		{"/image", `{"ref":"example/other:1","on":false}`},
		{"/preview-mode", `{"mode":"fail"}`},
		{"/preview-mode", `{"mode":"ok"}`},
	} {
		if rec := hook(t, h, "POST", call.path, call.body); rec.Code != http.StatusNoContent {
			t.Errorf("POST %s %s = %d %s", call.path, call.body, rec.Code, rec.Body)
		}
	}

	var st fakegame.State
	rec := hook(t, h, "GET", "/state", "")
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if len(st.Containers) != 1 {
		t.Fatalf("state = %+v", st)
	}
	c := st.Containers[0]
	if c.Name != "foreman-w1" || c.ID != id || c.Status != "running" || !strings.HasPrefix(c.IP, "127.") ||
		len(c.Players) != 1 || c.Players[0] != "alice" || !c.SaveHangs || c.RCONRefuse {
		t.Errorf("container state = %+v", c)
	}
	if len(st.Calls) == 0 {
		t.Error("State lists no Docker calls")
	}

	if rec := hook(t, h, "POST", "/crash", `{"name":"foreman-w1","code":139,"oom":true}`); rec.Code != http.StatusNoContent {
		t.Errorf("crash = %d %s", rec.Code, rec.Body)
	}
	if rec := hook(t, h, "POST", "/crash-loop", `{"name":"foreman-w1","on":true}`); rec.Code != http.StatusNoContent {
		t.Errorf("crash-loop = %d", rec.Code)
	}
	if rec := hook(t, h, "POST", "/hold-restarts", `{"name":"foreman-w1","on":true}`); rec.Code != http.StatusNoContent {
		t.Errorf("hold-restarts = %d", rec.Code)
	}
	if rec := hook(t, h, "POST", "/leave", `{"name":"foreman-w1","player":"alice"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("leave on a dead game = %d", rec.Code)
	}
}

func TestHookErrors(t *testing.T) {
	r := newRig(t, fakegame.Config{})
	h := r.game.HookHandler()
	for _, call := range []struct{ path, body string }{
		{"/join", `{"name":"foreman-nope","player":"alice"}`},
		{"/crash", `{"name":"foreman-nope"}`},
		{"/image", `{"on":true}`},
		{"/preview-mode", `{"mode":"sideways"}`},
		{"/chat", `{"name":"foreman-w1","player":"alice","text":"hi"}`},
		{"/chat", `{"name":"foreman-nope","player":"alice","text":"hi"}`},
		{"/port-in-use", `{"name":"foreman-w1"}`},
		{"/join", `{"name":"x","surprise":1}`},
		{"/join", `not json`},
	} {
		rec := hook(t, h, "POST", call.path, call.body)
		var out map[string]string
		if rec.Code != http.StatusBadRequest || json.Unmarshal(rec.Body.Bytes(), &out) != nil || out["error"] == "" {
			t.Errorf("POST %s %s = %d %s", call.path, call.body, rec.Code, rec.Body)
		}
	}
	if rec := hook(t, h, "GET", "/crash", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET /crash = %d", rec.Code)
	}
}

func TestStartServesOnTheGivenFolder(t *testing.T) {
	dir := t.TempDir()
	g, err := fakegame.Start(fakegame.Config{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	if g.Socket() != filepath.Join(dir, "docker.sock") || g.Host() != "unix://"+g.Socket() {
		t.Errorf("socket %s, host %s", g.Socket(), g.Host())
	}
	if _, err := os.Stat(g.Socket()); err != nil {
		t.Error(err)
	}
	g.Close()
	if _, err := os.Stat(dir); err != nil {
		t.Error("Close removed a folder it did not make")
	}
}

func TestStartRefusesAMissingFolder(t *testing.T) {
	if _, err := fakegame.Start(fakegame.Config{Dir: filepath.Join(t.TempDir(), "nope")}); err == nil {
		t.Error("no error for a folder that does not exist")
	}
}

func TestTheFakeCountsDockerCalls(t *testing.T) {
	r := newRig(t, fakegame.Config{})
	r.start("foreman-w1", image21, "unless-stopped")
	var posts int
	for _, c := range r.game.Daemon().Calls() {
		if c.Method == "POST" && c.Path == "/containers/create" {
			posts++
		}
	}
	if posts != 1 {
		t.Errorf("create calls = %d", posts)
	}
	if _, err := r.docker.InspectContainer(context.Background(), "foreman-w1"); err != nil {
		t.Error(err)
	}
}

func TestChatManyHook(t *testing.T) {
	r := newRig(t, fakegame.Config{})
	h := r.game.HookHandler()
	id := r.start("foreman-w1", image21, "no")
	if rec := hook(t, h, "POST", "/join", `{"name":"foreman-w1","player":"alice"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("join = %d", rec.Code)
	}
	if rec := hook(t, h, "POST", "/chat-many", `{"name":"foreman-w1","player":"alice","text":"m","count":50}`); rec.Code != http.StatusNoContent {
		t.Fatalf("chat-many = %d %s", rec.Code, rec.Body)
	}
	log := r.log(id)
	if n := strings.Count(log, " [CHAT] alice: m"); n != 50 {
		t.Errorf("log holds %d chat lines, want 50", n)
	}
	for _, want := range []string{" [CHAT] alice: m0\n", " [CHAT] alice: m49\n"} {
		if !strings.Contains(log, want) {
			t.Errorf("log lacks %q", want)
		}
	}
	for _, body := range []string{
		`{"name":"foreman-w1","player":"alice","text":"m","count":0}`,
		`{"name":"foreman-w1","player":"alice","text":"m","count":5001}`,
		`{"name":"foreman-w1","player":"bob","text":"m","count":2}`,
		`{"name":"foreman-nope","player":"alice","text":"m","count":2}`,
	} {
		if rec := hook(t, h, "POST", "/chat-many", body); rec.Code != http.StatusBadRequest {
			t.Errorf("chat-many %s = %d, want 400", body, rec.Code)
		}
	}
}

func TestChatOomAndPortInUseHooks(t *testing.T) {
	r := newRig(t, fakegame.Config{})
	h := r.game.HookHandler()
	id := r.start("foreman-w1", image21, "no")
	if rec := hook(t, h, "POST", "/join", `{"name":"foreman-w1","player":"alice"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("join = %d", rec.Code)
	}
	if rec := hook(t, h, "POST", "/chat", `{"name":"foreman-w1","player":"alice","text":"hello"}`); rec.Code != http.StatusNoContent {
		t.Errorf("chat = %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(r.log(id), " [CHAT] alice: hello\n") {
		t.Errorf("log lacks the chat line:\n%s", r.log(id))
	}
	if rec := hook(t, h, "POST", "/port-in-use", `{"name":"foreman-w2","port":"34198"}`); rec.Code != http.StatusNoContent {
		t.Errorf("port-in-use = %d %s", rec.Code, rec.Body)
	}
	if rec := hook(t, h, "POST", "/oom", `{"name":"foreman-w1","on":true}`); rec.Code != http.StatusNoContent {
		t.Errorf("oom = %d %s", rec.Code, rec.Body)
	}
	eventually(t, "the game to be killed", func() bool { return r.status(id) == "exited" })
	var st fakegame.State
	if err := json.Unmarshal(hook(t, h, "GET", "/state", "").Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	c := st.Containers[0]
	if !c.OOM || c.ExitCode != 137 {
		t.Errorf("state = %+v", c)
	}
}

// SPEC 10.3: the pull-fail hook makes a pull of the image fail, with the
// daemon's message or as a tag the registry lacks, so a browser test can
// show a failed update download.
func TestPullFailHook(t *testing.T) {
	r := newRig(t, fakegame.Config{})
	h := r.game.HookHandler()
	ctx := context.Background()
	for _, call := range []struct{ ref, text string }{
		{"example/broken:1", "toomanyrequests: rate limit reached"},
		{"example/gone:1", ""},
	} {
		body, err := json.Marshal(map[string]string{"ref": call.ref, "text": call.text})
		if err != nil {
			t.Fatal(err)
		}
		if rec := hook(t, h, "POST", "/pull-fail", string(body)); rec.Code != http.StatusNoContent {
			t.Fatalf("pull-fail %s = %d %s", call.ref, rec.Code, rec.Body)
		}
		err = r.docker.PullImage(ctx, call.ref)
		if call.text != "" && (err == nil || !strings.Contains(err.Error(), "rate limit")) {
			t.Errorf("pull of %s: %v, want the daemon's message", call.ref, err)
		}
		if call.text == "" && !errors.Is(err, docker.ErrNotFound) {
			t.Errorf("pull of %s: %v, want a missing tag", call.ref, err)
		}
	}
	if err := r.docker.PullImage(ctx, "example/fine:1"); err != nil {
		t.Errorf("a pull with no failure set failed: %v", err)
	}
	if rec := hook(t, h, "POST", "/pull-fail", `{"text":"no ref"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("pull-fail without a ref = %d", rec.Code)
	}
}
