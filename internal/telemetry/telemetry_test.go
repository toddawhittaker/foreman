package telemetry

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func upstreamCount(s Service, result string) float64 {
	return Read("foreman_upstream_requests_total", map[string]string{"service": string(s), "result": result})
}

func TestUpstreamCountsOKHTTPErrorAndFailed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/missing":
			w.WriteHeader(http.StatusNotFound)
		case "/moved":
			w.WriteHeader(http.StatusFound)
		}
	}))
	defer srv.Close()

	s := ServiceGitHub
	ok0, he0, f0 := upstreamCount(s, upstreamOK), upstreamCount(s, upstreamHTTPError), upstreamCount(s, upstreamFailed)
	dur0 := Read("foreman_upstream_duration_seconds", map[string]string{"service": string(s)})

	hc := &http.Client{
		Transport:     Upstream(s, nil),
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	for _, path := range []string{"/", "/moved", "/missing"} {
		resp, err := hc.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
	}
	dead := httptest.NewServer(http.NotFoundHandler())
	deadURL := dead.URL
	dead.Close()
	if resp, err := hc.Get(deadURL); err == nil {
		_ = resp.Body.Close()
		t.Fatal("a closed server answered")
	}

	if d := upstreamCount(s, upstreamOK) - ok0; d != 2 {
		t.Errorf("ok went up by %v, want 2 (a 302 is not an error)", d)
	}
	if d := upstreamCount(s, upstreamHTTPError) - he0; d != 1 {
		t.Errorf("http-error went up by %v, want 1", d)
	}
	if d := upstreamCount(s, upstreamFailed) - f0; d != 1 {
		t.Errorf("failed went up by %v, want 1", d)
	}
	if d := Read("foreman_upstream_duration_seconds", map[string]string{"service": string(s)}) - dur0; d != 4 {
		t.Errorf("durations went up by %v, want 4", d)
	}
}

func TestFixedSeriesStartAtZero(t *testing.T) {
	if n := seriesCount("foreman_upstream_requests_total"); n != 12 {
		t.Errorf("upstream series = %d; want 4 services by 3 results", n)
	}
	if n := seriesCount("foreman_scheduled_restarts_total"); n != 6 {
		t.Errorf("scheduled restart series = %d, want 6: done, skipped, cancelled, missed, failed and refused", n)
	}
	if n := seriesCount("foreman_signin_refused_total"); n != 5 {
		t.Errorf("sign-in refusal series = %d, want 5", n)
	}
}

func TestOperationBucketsAreTheSpecList(t *testing.T) {
	ObserveOperation(OpRollback, ResultRefused, 2*time.Second)
	want := []float64{1, 5, 10, 30, 60, 120, 300, 600, 1800, 3600}
	fams, _ := registry.Gather()
	for _, f := range fams {
		if f.GetName() != "foreman_operation_duration_seconds" {
			continue
		}
		for _, m := range f.GetMetric() {
			labels := map[string]string{}
			for _, l := range m.GetLabel() {
				labels[l.GetName()] = l.GetValue()
			}
			if labels["op"] != "rollback" || labels["result"] != "refused" {
				continue
			}
			var got []float64
			for _, b := range m.GetHistogram().GetBucket() {
				got = append(got, b.GetUpperBound())
				if wantN := map[bool]uint64{true: 0, false: 1}[b.GetUpperBound() < 2]; b.GetCumulativeCount() != wantN {
					t.Errorf("bucket le=%v holds %d, want %d", b.GetUpperBound(), b.GetCumulativeCount(), wantN)
				}
			}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("buckets %v, want %v", got, want)
			}
			return
		}
	}
	t.Fatal("the rollback series is missing")
}

func seriesCount(name string) int {
	fams, _ := registry.Gather()
	for _, f := range fams {
		if f.GetName() == name {
			return len(f.GetMetric())
		}
	}
	return 0
}

func TestBucketLists(t *testing.T) {
	if len(httpBuckets) != 13 || httpBuckets[0] != 0.005 || httpBuckets[12] != 60 {
		t.Errorf("http buckets %v", httpBuckets)
	}
	if len(upstreamBuckets) != 10 || upstreamBuckets[0] != 0.1 || upstreamBuckets[9] != 300 {
		t.Errorf("upstream buckets %v", upstreamBuckets)
	}
}

func TestResultOf(t *testing.T) {
	errRefused := errors.New("refused")
	isRefused := func(err error) bool { return errors.Is(err, errRefused) }
	for _, tc := range []struct {
		err  error
		want Result
	}{{nil, ResultOK}, {errRefused, ResultRefused}, {errors.New("boom"), ResultFailed}} {
		if got := ResultOf(tc.err, isRefused); got != tc.want {
			t.Errorf("ResultOf(%v) = %s, want %s", tc.err, got, tc.want)
		}
	}
	if ResultOf(errRefused, nil) != ResultFailed {
		t.Error("with no refused test every error is a failure")
	}
}

func TestHelpersCleanOutsideLabels(t *testing.T) {
	// The library panics on invalid UTF-8; the helpers must not.
	APICall("tool\xff", "read", APIOK)
	GameCrash("w-telemetry-test", "")
	if got := Read("foreman_game_crashes_total", map[string]string{"world": "w-telemetry-test", "reason": "unknown"}); got != 1 {
		t.Errorf("empty crash reason counted as unknown %v times, want 1", got)
	}
	if got := Read("foreman_api_calls_total", map[string]string{"tool": "tool\ufffd", "scope": "read", "result": "ok"}); got != 1 {
		t.Errorf("cleaned tool label read %v, want 1", got)
	}
}

func TestSetBuild(t *testing.T) {
	at := time.Unix(1_700_000_000, 0)
	SetBuild("v1.2.3", "abc123", at)
	if got := Read("foreman_build_info", map[string]string{"version": "v1.2.3", "commit": "abc123"}); got != 1 {
		t.Errorf("build info = %v", got)
	}
	if got := Read("foreman_start_time_seconds", nil); got != 1_700_000_000 {
		t.Errorf("start time = %v", got)
	}
	if seriesCount("go_goroutines") != 1 {
		t.Error("the Go and process collectors are not registered")
	}
}
