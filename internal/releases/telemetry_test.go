package releases

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/toddawhittaker/foreman/internal/telemetry"
)

func upstreamCount(s telemetry.Service, result string) float64 {
	return telemetry.Read("foreman_upstream_requests_total", map[string]string{"service": string(s), "result": result})
}

// SPEC 24.6: the release list counts as factorio-releases and the tag
// list as docker-hub, though one client asks both.
func TestRequestsAreCountedByService(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest" {
			_, _ = io.WriteString(w, `{"stable":{"headless":"2.0.77"}}`)
			return
		}
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	list, hub := upstreamCount(telemetry.ServiceFactorioReleases, "ok"), upstreamCount(telemetry.ServiceDockerHub, "http-error")
	c := NewForTest(srv.URL+"/tags", srv.URL+"/latest")
	if _, err := c.Latest(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Versions(context.Background()); err == nil {
		t.Fatal("a refusing tag list answered")
	}
	if d := upstreamCount(telemetry.ServiceFactorioReleases, "ok") - list; d != 1 {
		t.Errorf("factorio-releases ok rose by %v, want 1", d)
	}
	if d := upstreamCount(telemetry.ServiceDockerHub, "http-error") - hub; d != 1 {
		t.Errorf("docker-hub http-error rose by %v, want 1", d)
	}
}
