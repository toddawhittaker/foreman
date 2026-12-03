package game

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/toddawhittaker/foreman/internal/game/crashreasons"
)

// loseStartReply runs the rig's controller through a proxy that passes the
// first start of a container on to Docker, so the game starts, and then
// loses Docker's reply: lose answers the caller in place of it. Inspect,
// stop and every other call go through untouched.
func loseStartReply(r *rig, lose func(w http.ResponseWriter)) {
	var mu sync.Mutex
	lost := false
	r.proxyDocker(rigOptions{}, func(w http.ResponseWriter, req *http.Request, next http.Handler) {
		mu.Lock()
		first := !lost && req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/start")
		lost = lost || first
		mu.Unlock()
		if !first {
			next.ServeHTTP(w, req)
			return
		}
		next.ServeHTTP(httptest.NewRecorder(), req)
		lose(w)
	})
}

// SPEC 7.3: a start whose outcome Docker never confirmed, because its reply
// was lost on the way or a proxy in front of Docker answered for it, may
// have started the game. Foreman reports the start failed, so it stops the
// container, and what runs matches what it reports.
func TestStartWhoseReplyIsLostStopsTheGame(t *testing.T) {
	cases := map[string]func(w http.ResponseWriter){
		"connection cut": func(w http.ResponseWriter) {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
		},
		"gateway timeout": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusGatewayTimeout)
			_, _ = w.Write([]byte(`{"message":"upstream timed out"}`))
		},
		"bad gateway": func(w http.ResponseWriter) {
			w.WriteHeader(http.StatusBadGateway)
		},
	}
	for name, lose := range cases {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, rigOptions{noRun: true})
			loseStartReply(r, lose)
			id := r.newWorld("Lost start")
			if err := r.c.Start(context.Background(), id, admin, StartOptions{}); err == nil {
				t.Fatal("the start reported success, want the lost reply")
			}
			if s := r.container(id).Status; s == "running" {
				t.Errorf("container %s after the failed start, want it stopped", s)
			}
			eventually(t, func() bool { return r.c.Status(id).State == StateStopped }, "the failed start shown stopped")
		})
	}
}

// SPEC 7.3, 8.7: Docker's own refusal to start, such as a port in use, is
// definite: the game never ran, so the start is reported as refused, with
// its reason, and no stop is sent.
func TestStartDockerRefusesSendsNoStop(t *testing.T) {
	r := newRig(t, rigOptions{})
	id := r.newWorld("Port")
	r.game.FailStartPortInUse(ContainerName(id), "34197")
	err := r.c.Start(context.Background(), id, admin, StartOptions{})
	if se, ok := errors.AsType[*StartError](err); !ok || se.Kind != StartDockerRefused || se.Reason.Kind != crashreasons.PortInUse {
		t.Fatalf("start = %#v, want a port-in-use StartError", err)
	}
	for _, call := range r.calls("POST ") {
		if strings.HasSuffix(call, "/stop") {
			t.Errorf("a stop was sent after a refused start: %s", call)
		}
	}
}
