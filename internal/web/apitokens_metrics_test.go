package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/auth"
)

// SPEC 12.10 and 24.2: the create form offers the metrics scope, and a
// metrics token's created page gives the /metrics address, not MCP's or the
// REST API's, with how to send the token.
func TestAPITokenCreateMetrics(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	page := hn.get(PathAPITokens, withCookie(c)).Body.String()
	if !strings.Contains(page, `value="metrics" id="scope-metrics"`) || !strings.Contains(page, `id="scope-metrics-hint"`) {
		t.Error("the form offers no metrics scope with a hint")
	}
	secret, rec := hn.createToken(c, "Prometheus", auth.ScopeMetrics)
	if rec.Code != http.StatusOK || secret == "" {
		t.Fatalf("create: %d, secret found %v", rec.Code, secret != "")
	}
	body := rec.Body.String()
	if !strings.Contains(body, `>http://example.com/metrics</textarea>`) {
		t.Error("the created page lacks the /metrics address")
	}
	if strings.Contains(body, `id="token-endpoint"`) || strings.Contains(body, `id="token-api-base"`) {
		t.Error("the created page shows the MCP or REST API address for a metrics token")
	}
	if !strings.Contains(body, "Authorization: Bearer") {
		t.Error("the created page does not say how to send the token")
	}
	if strings.Contains(body, `id="access-off-note"`) {
		t.Error("a metrics token is warned about MCP and REST API access, which it does not use")
	}
	if strings.Contains(body, `datetime="0001-`) {
		t.Error("the created page shows a year-1 expiry")
	}
	tok, err := hn.tokensFor(t).Check(context.Background(), secret)
	if err != nil || tok.Scope != auth.ScopeMetrics {
		t.Errorf("the shown secret: %v, scope %q", err, tok.Scope)
	}
	if got := strings.Join(hn.audits(AuditTokenCreate), "|"); !strings.Contains(got, "scope=metrics") {
		t.Errorf("audit %q", got)
	}
}

// SPEC 12.10, 24.2: a FOREMAN_PUBLIC_URL with a path prefix puts the
// /metrics address under it, as it does MCP's.
func TestAPITokenMetricsAddressKeepsPublicURLPath(t *testing.T) {
	hn := newHarness(t, map[string]string{"FOREMAN_PUBLIC_URL": "https://example.org/foreman/"})
	c := hn.signIn()
	_, rec := hn.createToken(c, "p", auth.ScopeMetrics)
	if !strings.Contains(rec.Body.String(), ">https://example.org/foreman/metrics</textarea>") {
		t.Error("the /metrics address ignores FOREMAN_PUBLIC_URL")
	}
}

// SPEC 12.10, "Period": the list shows a metrics token's expiry as Never,
// with no Renew button, long after 30 days.
func TestAPITokenMetricsListShowsNever(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	hn.createToken(c, "Prometheus", auth.ScopeMetrics)
	tok := hn.tokenNamed("Prometheus")
	hn.clock.Advance(90 * 24 * time.Hour)
	c = hn.signInAgain("alice")
	list := hn.get(PathAPITokens, withCookie(c)).Body.String()
	card := list[strings.Index(list, `id="token-`):]
	card = card[:strings.Index(card, "</li>")]
	if !strings.Contains(card, `<div class="token-card__expires"><dt>Expires</dt><dd>Never</dd></div>`) {
		t.Errorf("the expiry is not Never: %s", card)
	}
	if strings.Contains(card, tokenPath(tok.ID, "renew")) || strings.Contains(card, "Expired") {
		t.Error("a metrics token offers Renew or shows Expired")
	}
	if !strings.Contains(card, tokenPath(tok.ID, "revoke")) {
		t.Error("a metrics token cannot be revoked")
	}
}

// SPEC 12.10: a metrics token cannot be renewed. The refusal is a 409 in
// place, like the revoked case, not a 500 with an error log.
func TestAPITokenRenewMetricsRefused(t *testing.T) {
	hn := newHarness(t, nil)
	c := hn.signIn()
	hn.createToken(c, "Prometheus", auth.ScopeMetrics)
	tok := hn.tokenNamed("Prometheus")
	rec := hn.post(tokenPath(tok.ID, "renew"), url.Values{}, withCookie(c))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "never expires") {
		t.Errorf("renew a metrics token: %d", rec.Code)
	}
	if strings.Contains(hn.logs.String(), "level=ERROR") || strings.Contains(hn.logs.String(), `"level":"ERROR"`) {
		t.Errorf("the refusal logged an error: %s", hn.logs.String())
	}
	if n := len(hn.audits(AuditTokenRenew)); n != 0 {
		t.Errorf("%d renew audits, want 0", n)
	}
}

// SPEC 12.10: another user's renew of a metrics token is not found, as for
// any other token, before the never-expires refusal could say it exists.
func TestAPITokenRenewMetricsOtherUserNotFound(t *testing.T) {
	hn := newHarness(t, nil)
	alice := hn.signIn()
	hn.createToken(alice, "Prometheus", auth.ScopeMetrics)
	tok := hn.tokenNamed("Prometheus")
	hn.addUser("bob", testPassword)
	bob := sessionCookie(hn.post(PathSignIn, signInForm("bob", testPassword)))
	rec := hn.post(tokenPath(tok.ID, "renew"), url.Values{}, withCookie(bob))
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), "never expires") {
		t.Errorf("bob renewing alice's metrics token: %d", rec.Code)
	}
	if n := len(hn.audits(AuditTokenRenew)); n != 0 {
		t.Errorf("%d renew audits, want 0", n)
	}
}
