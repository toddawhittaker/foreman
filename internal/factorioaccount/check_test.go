package factorioaccount

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/secret"
)

const (
	checkUser  = "portal-user-7731"
	checkToken = "portal-token-5509"
)

// fakeUpdater answers as factorio.com's updater list: 200 for its own
// account, 401 for any other, and status for every request when set.
func fakeUpdater(t *testing.T, status int, seen *[]string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if seen != nil {
			*seen = append(*seen, r.Method+" "+r.URL.Path)
		}
		switch {
		case status != 0:
			w.WriteHeader(status)
		case r.URL.Query().Get("username") == checkUser && r.URL.Query().Get("token") == checkToken:
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"message":"Username and token don't match","status":401}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func acct(user, token string) Account {
	return Account{Username: secret.New(user), Token: secret.New(token)}
}

// A match, a mismatch and every other answer, each as SPEC 9.11 says; no
// error holds the username or the token.
func TestCheckAnswers(t *testing.T) {
	var seen []string
	ok := fakeUpdater(t, 0, &seen)
	c := NewCheckerFor(ok.URL + "/get-available-versions")
	if err := c.Check(context.Background(), acct(checkUser, checkToken)); err != nil {
		t.Errorf("a match: %v", err)
	}
	if err := c.Check(context.Background(), acct(checkUser, "typo-token")); !errors.Is(err, ErrRejected) {
		t.Errorf("a mismatch: %v, want ErrRejected", err)
	}
	if len(seen) != 2 || seen[0] != "GET /get-available-versions" {
		t.Errorf("asked %q", seen)
	}
	for _, status := range []int{http.StatusInternalServerError, http.StatusForbidden, http.StatusFound} {
		c := NewCheckerFor(fakeUpdater(t, status, nil).URL)
		if err := c.Check(context.Background(), acct(checkUser, checkToken)); !errors.Is(err, ErrUnchecked) {
			t.Errorf("status %d: %v, want ErrUnchecked", status, err)
		}
	}
	// Nothing listening, and a server too slow to answer.
	dead := httptest.NewServer(http.NotFoundHandler())
	dead.Close()
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	t.Cleanup(slow.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	for name, run := range map[string]func() error{
		"no server": func() error { return NewCheckerFor(dead.URL).Check(context.Background(), acct(checkUser, checkToken)) },
		"timeout":   func() error { return NewCheckerFor(slow.URL).Check(ctx, acct(checkUser, checkToken)) },
	} {
		err := run()
		if !errors.Is(err, ErrUnchecked) {
			t.Errorf("%s: %v, want ErrUnchecked", name, err)
		}
		if strings.Contains(err.Error(), checkToken) || strings.Contains(err.Error(), checkUser) {
			t.Errorf("%s: the error holds a value: %v", name, err)
		}
	}
}

// A check never follows a redirect, which would carry the token elsewhere,
// and gives up after its own timeout.
func TestCheckerLimits(t *testing.T) {
	c := NewChecker()
	if c.hc.Timeout != checkTimeout || checkTimeout != 10*time.Second {
		t.Errorf("timeout %v", c.hc.Timeout)
	}
	if err := c.hc.CheckRedirect(nil, nil); !errors.Is(err, http.ErrUseLastResponse) {
		t.Error("a redirect would be followed")
	}
	// It goes through the proxy the environment names, as the release check does.
	inner, _ := c.hc.Transport.(interface{ Unwrap() http.RoundTripper })
	if tr, ok := inner.Unwrap().(*http.Transport); !ok || tr.Proxy == nil {
		t.Error("the check ignores the proxy settings")
	}
	if c.url != "https://updater.factorio.com/get-available-versions" {
		t.Errorf("asks %s", c.url)
	}
}

// With no checker the service asks nothing.
func TestServiceWithoutCheckerAsksNothing(t *testing.T) {
	s := &Service{box: &secret.Box{}}
	if err := s.Check(context.Background(), acct(checkUser, "anything")); err != nil {
		t.Errorf("Check = %v", err)
	}
}

// An account set by the environment, or with no key to store one, is
// refused before factorio.com is asked, so a save reveals nothing about a
// pair (SPEC 9.11, 14).
func TestCheckAsksNothingWhenNothingCanBeStored(t *testing.T) {
	var seen []string
	url := fakeUpdater(t, 0, &seen).URL
	env, err := New(acct("env-user", "env-token"), secret.New("keykeykeykeykeykeykeykeykeykeykey"), nil)
	if err != nil {
		t.Fatal(err)
	}
	nokey, err := New(Account{}, secret.Secret{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for want, s := range map[error]*Service{ErrFromEnvironment: env, ErrNoSecretKey: nokey} {
		s.UseChecker(NewCheckerFor(url))
		if err := s.Check(context.Background(), acct(checkUser, checkToken)); !errors.Is(err, want) {
			t.Errorf("Check = %v, want %v", err, want)
		}
	}
	if len(seen) != 0 {
		t.Errorf("factorio.com was asked: %q", seen)
	}
}
