package updatecheck

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/toddawhittaker/foreman/internal/releases"
	"github.com/toddawhittaker/foreman/internal/telemetry"
)

const releaseList = `{"stable":{"headless":"2.0.77"},"experimental":{"headless":"2.1.24"}}`

// gameServers starts a fake GitHub and a fake release list, and returns a
// checker that reads both, and the count of release list reads.
func gameServers(t *testing.T, enabled func(context.Context) bool, github, list http.HandlerFunc) (*Checker, *atomic.Int32) {
	t.Helper()
	var reads atomic.Int32
	gh := httptest.NewServer(github)
	t.Cleanup(gh.Close)
	rl := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		list(w, r)
	}))
	t.Cleanup(rl.Close)
	c := testChecker(gh.URL, enabled)
	c.WatchGame(releases.NewForTest("http://unused.invalid/", rl.URL))
	return c, &reads
}

func reply(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, body) }
}

func upstream(s telemetry.Service, result string) float64 {
	return telemetry.Read("foreman_upstream_requests_total", map[string]string{"service": string(s), "result": result})
}

// SPEC 24.12: while the switch is on, the check keeps the newest stable
// game release in memory.
func TestCheckReadsTheGameReleaseList(t *testing.T) {
	ghOK := upstream(telemetry.ServiceGitHub, "ok")
	listOK := upstream(telemetry.ServiceFactorioReleases, "ok")
	c, reads := gameServers(t, on, reply(`{"tag_name":"v1.3.0"}`), reply(releaseList))
	if _, ok := c.NewestGame(context.Background()); ok {
		t.Fatal("NewestGame answered before the first read")
	}
	c.checkOnce(context.Background())
	got, ok := c.NewestGame(context.Background())
	if !ok || got != "2.0.77" {
		t.Fatalf("NewestGame = %q, %v; want the stable 2.0.77", got, ok)
	}
	if reads.Load() != 1 {
		t.Errorf("release list reads = %d, want 1", reads.Load())
	}
	if d := upstream(telemetry.ServiceGitHub, "ok") - ghOK; d != 1 {
		t.Errorf("github ok went up by %v, want 1", d)
	}
	if d := upstream(telemetry.ServiceFactorioReleases, "ok") - listOK; d != 1 {
		t.Errorf("factorio-releases ok went up by %v, want 1", d)
	}
}

// SPEC 14.10, 24.12: nothing is read while the switch is off, and a value
// kept from before is not shown.
func TestGameReadSkippedWithSwitchOff(t *testing.T) {
	c, reads := gameServers(t, off, reply(`{"tag_name":"v1.3.0"}`), reply(releaseList))
	c.gameNewest = "2.0.70"
	c.checkOnce(context.Background())
	if reads.Load() != 0 {
		t.Error("the release list was read with the switch off")
	}
	if got, ok := c.NewestGame(context.Background()); ok {
		t.Errorf("NewestGame = %q with the switch off", got)
	}
}

// SPEC 24.12: a failed read keeps the last answer. The release list's
// limits of SPEC 14.10 apply: no redirects, at most 64 KB.
func TestGameReadFailureKeepsLastAnswer(t *testing.T) {
	cases := map[string]http.HandlerFunc{
		"status":    func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusInternalServerError) },
		"bad JSON":  reply(`{"stable":`),
		"oversized": reply(`{"stable":{"headless":"2.0.77"},"x":"` + strings.Repeat("a", 64<<10) + `"}`),
		"redirect": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/elsewhere", http.StatusFound)
		},
		"unsupported stable line": reply(`{"stable":{"headless":"0.17.79"},"experimental":{"headless":"2.1.24"}}`),
	}
	for name, h := range cases {
		t.Run(name, func(t *testing.T) {
			c, reads := gameServers(t, on, reply(`{"tag_name":"v1.3.0"}`), h)
			c.gameNewest = "2.0.70"
			c.checkOnce(context.Background())
			if reads.Load() == 0 {
				t.Fatal("the release list was not read")
			}
			if got, ok := c.NewestGame(context.Background()); !ok || got != "2.0.70" {
				t.Errorf("NewestGame = %q, %v; want the last answer 2.0.70", got, ok)
			}
		})
	}
}

// A failed GitHub check does not stop the game read.
func TestGameReadRunsWhenGitHubFails(t *testing.T) {
	failed := upstream(telemetry.ServiceGitHub, "http-error")
	c, _ := gameServers(t, on, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusForbidden) }, reply(releaseList))
	c.checkOnce(context.Background())
	if got, ok := c.NewestGame(context.Background()); !ok || got != "2.0.77" {
		t.Errorf("NewestGame = %q, %v", got, ok)
	}
	if d := upstream(telemetry.ServiceGitHub, "http-error") - failed; d != 1 {
		t.Errorf("github http-error went up by %v, want 1", d)
	}
}

func TestNewestGameOnNilChecker(t *testing.T) {
	var c *Checker
	if _, ok := c.NewestGame(context.Background()); ok {
		t.Error("a nil checker answered")
	}
}
