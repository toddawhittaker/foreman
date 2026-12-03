package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc/oidctest"
)

// tokenProvider is an identity provider whose token endpoint answers any
// code with an ID token holding the claims edit leaves.
func tokenProvider(t *testing.T, edit func(claims map[string]any)) *OIDC {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	disc := &oidctest.Server{
		PublicKeys: []oidctest.PublicKey{{PublicKey: key.Public(), KeyID: "k", Algorithm: "ES256"}},
		Algorithms: []string{"ES256"},
	}
	var srv *httptest.Server
	mux := http.NewServeMux()
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, _ *http.Request) {
		now := time.Now()
		claims := map[string]any{
			"iss": srv.URL, "sub": "subject", "aud": "c", "nonce": "n",
			"exp": now.Add(time.Minute).Unix(), "iat": now.Unix(),
			"preferred_username": "player", "groups": []string{"g"},
		}
		edit(claims)
		b, _ := json.Marshal(claims)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "a", "token_type": "Bearer", "expires_in": 60,
			"id_token": oidctest.SignIDToken(key, "k", "ES256", string(b)),
		})
	})
	mux.Handle("/", disc)
	srv = httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	disc.SetIssuer(srv.URL)
	return oidcFor(srv)
}

// SPEC 12.7, 14.1: an ID token is Foreman's only when Foreman is its sole
// audience and no other client is named as the party it was issued to.
func TestOIDCFinishChecksAudienceAndAuthorizedParty(t *testing.T) {
	tests := []struct {
		name   string
		edit   func(map[string]any)
		refuse bool
	}{
		{"sole audience, no azp", func(map[string]any) {}, false},
		{"sole audience, azp is Foreman", func(c map[string]any) { c["azp"] = "c" }, false},
		{"sole audience as a list", func(c map[string]any) { c["aud"] = []string{"c"} }, false},
		{"sole audience, azp is another client", func(c map[string]any) { c["azp"] = "other" }, true},
		{"sole audience, empty azp", func(c map[string]any) { c["azp"] = "" }, true},
		{"extra audience, azp is another client", func(c map[string]any) {
			c["aud"], c["azp"] = []string{"c", "other"}, "other"
		}, true},
		{"extra audience, azp is Foreman", func(c map[string]any) {
			c["aud"], c["azp"] = []string{"c", "other"}, "c"
		}, true},
		{"extra audience, no azp", func(c map[string]any) { c["aud"] = []string{"other", "c"} }, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := tokenProvider(t, tt.edit)
			id, err := o.Finish(context.Background(), "code", "verifier", "n")
			if !tt.refuse {
				if err != nil || id.Subject != "subject" {
					t.Fatalf("Finish: %+v, %v", id, err)
				}
				return
			}
			if !errors.Is(err, ErrOIDCRefused) {
				t.Fatalf("Finish: %+v, %v; want ErrOIDCRefused", id, err)
			}
			if strings.Contains(err.Error(), "other") {
				t.Errorf("the error quotes a claim: %v", err)
			}
		})
	}
}

// SPEC 14.8, 14.14: a failed discovery logs fixed words, never the
// provider's answer: neither an error page's body nor the issuer it named.
func TestOIDCDiscoveryErrorQuotesNothing(t *testing.T) {
	const sentinel = "SENTINEL-upstream-diagnostic"
	tests := []struct {
		name string
		h    func(srv **httptest.Server) http.HandlerFunc
	}{
		{"error page", func(**httptest.Server) http.HandlerFunc {
			return func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, sentinel+" db=postgres://user:pw@host", http.StatusInternalServerError)
			}
		}},
		{"other issuer", func(srv **httptest.Server) http.HandlerFunc {
			return func(w http.ResponseWriter, _ *http.Request) {
				doc := discoveryJSON((*srv).URL, "https")
				_, _ = w.Write([]byte(strings.Replace(doc, `"issuer":"`+(*srv).URL, `"issuer":"https://`+sentinel, 1)))
			}
		}},
		{"unreadable", func(**httptest.Server) http.HandlerFunc {
			return func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(sentinel + " not json"))
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var srv *httptest.Server
			srv = discoveryServer(t, tt.h(&srv))
			_, err := oidcFor(srv).Begin(context.Background())
			if !errors.Is(err, ErrOIDCUnavailable) {
				t.Fatalf("Begin: %v, want ErrOIDCUnavailable", err)
			}
			if strings.Contains(err.Error(), sentinel) {
				t.Errorf("the error quotes the provider's answer: %v", err)
			}
		})
	}
}
