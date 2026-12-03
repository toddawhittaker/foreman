package telemetry

import (
	"net/http"
	"time"
)

// Upstream wraps next, or http.DefaultTransport when next is nil, so each
// request to service counts in foreman_upstream_requests_total and
// foreman_upstream_duration_seconds. The time is until the reply's headers
// arrive. A status of 400 or above is http-error; no reply is failed.
func Upstream(service Service, next http.RoundTripper) http.RoundTripper {
	if next == nil {
		next = http.DefaultTransport
	}
	return upstreamTransport{service: service, next: next}
}

type upstreamTransport struct {
	service Service
	next    http.RoundTripper
}

func (t upstreamTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	start := time.Now()
	resp, err := t.next.RoundTrip(req)
	result := upstreamOK
	switch {
	case err != nil:
		result = upstreamFailed
	case resp.StatusCode >= 400:
		result = upstreamHTTPError
	}
	observeUpstream(t.service, result, time.Since(start))
	return resp, err
}

// Unwrap returns the wrapped transport.
func (t upstreamTransport) Unwrap() http.RoundTripper { return t.next }
