package factorioaccount

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/toddawhittaker/foreman/internal/telemetry"
)

// checkURL is factorio.com's updater list. It only reads, and answers 401
// when the username and token do not match (SPEC 9.11).
const checkURL = "https://updater.factorio.com/get-available-versions"

// checkTimeout bounds one check, so a save never waits long on factorio.com.
const checkTimeout = 10 * time.Second

// Results of a check other than a match.
var (
	// ErrRejected means factorio.com said the username and token do not match.
	ErrRejected = errors.New("factorio.com says the username and token don't match")
	// ErrUnchecked means factorio.com could not be asked, or gave another
	// answer, so the account is saved without being checked. It never
	// carries the request's error, whose address holds the token.
	ErrUnchecked = errors.New("factorio.com could not be asked whether the account works")
)

// Checker asks factorio.com whether a username and token match.
type Checker struct {
	url string
	hc  *http.Client
}

// NewChecker returns a checker for factorio.com, through the proxy the
// environment names, as the release check goes.
func NewChecker() *Checker { return NewCheckerFor(checkURL) }

// NewCheckerFor returns a checker that asks rawURL, for tests.
func NewCheckerFor(rawURL string) *Checker {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.Proxy = http.ProxyFromEnvironment
	return &Checker{url: rawURL, hc: &http.Client{
		Transport: telemetry.Upstream(telemetry.ServiceFactorioReleases, tr),
		Timeout:   checkTimeout,
		// A redirect would carry the token to another address.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// Check asks whether acct's username and token match. It returns nil for a
// match, ErrRejected for a 401, and ErrUnchecked for anything else. No
// error it returns holds either value.
func (c *Checker) Check(ctx context.Context, acct Account) error {
	q := url.Values{"username": {acct.Username.Reveal()}, "token": {acct.Token.Reveal()}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url+"?"+q.Encode(), nil)
	if err != nil {
		return ErrUnchecked
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return ErrUnchecked
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return ErrRejected
	case resp.StatusCode == http.StatusOK:
		return nil
	}
	return ErrUnchecked
}
