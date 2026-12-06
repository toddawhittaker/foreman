package releases

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
)

// The child test runs in its own process because net/http reads the proxy
// environment once per process, so t.Setenv cannot change it for a test.
const proxyChildEnv = "FOREMAN_RELEASES_PROXY_CHILD"

const (
	proxiedHub    = "hub.proxied.test"
	proxiedLatest = "latest.proxied.test"
	directHost    = "direct.invalid"
)

// proxySeen is one request the fake proxy received.
type proxySeen struct{ Method, Host string }

// 10.2, 10.7: the shipped client reaches Docker Hub and factorio.com
// through the proxy the environment names (HTTP_PROXY, HTTPS_PROXY), and
// goes direct for a host NO_PROXY lists.
func TestReleasesUseTheProxyFromTheEnvironment(t *testing.T) {
	if os.Getenv(proxyChildEnv) != "" {
		t.Skip("runs only in the parent process")
	}
	hub := newHub(t)
	latest := newStub(t, http.StatusOK, fixture(t, "latest.json"))

	var mu sync.Mutex
	var seen []proxySeen
	proxy := newProxy(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, proxySeen{r.Method, r.Host})
		mu.Unlock()
		switch {
		case r.Method == http.MethodConnect:
			// A tunnel is refused: the test only needs to see it was asked for.
			http.Error(w, "no tunnels here", http.StatusForbidden)
		case r.URL.Host == proxiedHub:
			hub.Config.Handler.ServeHTTP(w, r)
		case r.URL.Host == proxiedLatest:
			latest.Config.Handler.ServeHTTP(w, r)
		default:
			http.Error(w, "unknown host", http.StatusBadGateway)
		}
	})

	cmd := exec.Command(os.Args[0], "-test.run=^TestReleasesThroughProxyChild$", "-test.v", "-test.count=1") //nolint:gosec // the test binary itself
	cmd.Env = append(withoutProxyEnv(os.Environ()),
		proxyChildEnv+"=1",
		"HTTP_PROXY="+proxy.URL,
		"HTTPS_PROXY="+proxy.URL,
		"NO_PROXY="+directHost,
	)
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "--- PASS: TestReleasesThroughProxyChild") {
		t.Fatalf("child process failed: %v\n%s", err, out)
	}

	mu.Lock()
	defer mu.Unlock()
	has := func(method, host string) bool {
		for _, s := range seen {
			if s.Method == method && s.Host == host {
				return true
			}
		}
		return false
	}
	if !has(http.MethodGet, proxiedHub) {
		t.Errorf("the tag list was not fetched through the proxy; proxy saw %+v", seen)
	}
	if !has(http.MethodGet, proxiedLatest) {
		t.Errorf("the release list was not fetched through the proxy; proxy saw %+v", seen)
	}
	if !has(http.MethodConnect, "factorio.com:443") {
		t.Errorf("the shipped client did not tunnel to factorio.com through the proxy; proxy saw %+v", seen)
	}
	for _, s := range seen {
		if strings.HasPrefix(s.Host, directHost) {
			t.Errorf("a NO_PROXY host went through the proxy: %+v", s)
		}
	}
}

// TestReleasesThroughProxyChild runs in the child process started above,
// with the proxy environment set.
func TestReleasesThroughProxyChild(t *testing.T) {
	if os.Getenv(proxyChildEnv) == "" {
		t.Skip("runs only as the child of TestReleasesUseTheProxyFromTheEnvironment")
	}
	ctx := context.Background()

	c := NewForTest("http://"+proxiedHub+hubPath, "http://"+proxiedLatest+"/api/latest-releases")
	versions, err := c.Versions(ctx)
	if err != nil {
		t.Fatalf("Versions through the proxy: %v", err)
	}
	if len(versions) == 0 {
		t.Fatal("Versions through the proxy returned nothing")
	}
	got, err := c.Latest(ctx)
	if err != nil {
		t.Fatalf("Latest through the proxy: %v", err)
	}
	if got != wantFixtureLatest {
		t.Fatalf("Latest through the proxy = %+v, want %+v", got, wantFixtureLatest)
	}

	// The real addresses are https, so the client asks the proxy for a
	// tunnel; the fake proxy refuses it, so no request reaches the real sites.
	if _, err := New().Latest(ctx); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("New().Latest with a refusing proxy: err = %v, want ErrUnreachable", err)
	}

	// NO_PROXY skips the proxy, so this host is resolved by a real DNS lookup;
	// the .invalid name (RFC 6761) never resolves, so the call fails.
	direct := NewForTest("http://"+directHost+hubPath, "http://"+directHost+"/api/latest-releases")
	if _, err := direct.Latest(ctx); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("Latest from an unresolvable NO_PROXY host: err = %v, want ErrUnreachable", err)
	}
}

func newProxy(t *testing.T, h http.HandlerFunc) *httptest.Server {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s
}

func withoutProxyEnv(env []string) []string {
	var out []string
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(name) {
		case "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY", "REQUEST_METHOD":
			continue
		}
		out = append(out, kv)
	}
	return out
}
