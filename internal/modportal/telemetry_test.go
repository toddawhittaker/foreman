package modportal

import (
	"context"
	"net/http"
	"testing"

	"github.com/toddawhittaker/foreman/internal/telemetry"
)

func portalCount(result string) float64 {
	return telemetry.Read("foreman_upstream_requests_total", map[string]string{"service": string(telemetry.ServiceModPortal), "result": result})
}

// SPEC 24.6: each request to the portal counts as mod-portal, by result.
func TestPortalRequestsAreCounted(t *testing.T) {
	p, c, _ := fakePortal(t)
	ok, httpErr := portalCount("ok"), portalCount("http-error")
	if _, err := c.Mod(context.Background(), "Flow Control"); err != nil {
		t.Fatal(err)
	}
	p.FailAPI(http.StatusBadGateway)
	if _, err := c.Mod(context.Background(), "flib"); err == nil {
		t.Fatal("a failing portal answered")
	}
	if d := portalCount("ok") - ok; d != 1 {
		t.Errorf("ok rose by %v, want 1", d)
	}
	if d := portalCount("http-error") - httpErr; d != 1 {
		t.Errorf("http-error rose by %v, want 1", d)
	}
}
