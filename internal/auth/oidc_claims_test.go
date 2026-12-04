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
	return tokenProviderAt(t, "", edit)
}

// tokenProviderAt is tokenProvider under the issuer name issuer, its
// requests sent to the test server whatever host they name; "" is the
// test server's own address.
func tokenProviderAt(t *testing.T, issuer string, edit func(claims map[string]any)) *OIDC {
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
			"iss": issuer, "sub": "subject", "aud": "c", "nonce": "n",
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
	if issuer == "" {
		issuer = srv.URL
		disc.SetIssuer(issuer)
		return oidcFor(srv)
	}
	disc.SetIssuer(issuer)
	o := oidcFor(srv)
	o.set.Issuer = issuer
	o.client.Transport = cappedTransport{base: toServer{srv}}
	return o
}

// toServer sends every request to the test server.
type toServer struct{ srv *httptest.Server }

func (s toServer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL.Host = strings.TrimPrefix(s.srv.URL, "https://")
	return s.srv.Client().Transport.RoundTrip(r)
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

// SPEC 12.7, 14.1: an ID token is Foreman's only under the configured
// issuer exactly. The library takes "accounts.google.com" for the issuer
// "https://accounts.google.com"; Foreman does not, since an account link is
// keyed by the issuer string.
func TestOIDCFinishRefusesAnotherIssuerName(t *testing.T) {
	const issuer = "https://accounts.google.com"
	o := tokenProviderAt(t, issuer, func(map[string]any) {})
	if id, err := o.Finish(context.Background(), "code", "verifier", "n"); err != nil || id.Issuer != issuer {
		t.Fatalf("the configured issuer: %+v, %v", id, err)
	}
	o = tokenProviderAt(t, issuer, func(c map[string]any) { c["iss"] = "accounts.google.com" })
	if _, err := o.Finish(context.Background(), "code", "verifier", "n"); !errors.Is(err, ErrOIDCRefused) {
		t.Fatalf("Finish: %v, want ErrOIDCRefused", err)
	}
}

// SPEC 14.8, 14.14: a fetch that never reached the provider keeps the
// network error, so an operator can tell why; it quotes no answer.
func TestOIDCDiscoveryKeepsTheNetworkError(t *testing.T) {
	srv := discoveryServer(t, func(http.ResponseWriter, *http.Request) {})
	o := oidcFor(srv)
	srv.Close()
	_, err := o.Begin(context.Background())
	if !errors.Is(err, ErrOIDCUnavailable) || !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("Begin: %v, want ErrOIDCUnavailable with the network error", err)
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
