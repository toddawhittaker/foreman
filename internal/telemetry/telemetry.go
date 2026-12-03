// Package telemetry holds Foreman's Prometheus metrics (SPEC 24) and the
// log handler that cleans every logged value (SPEC 15.4). Only this package
// and the /metrics endpoint import the Prometheus library, and every metric
// lives on Foreman's own registry, never the library's global one
// (STACK 12).
//
// Counters and histograms are written where the event happens, through the
// helpers below. Gauges are read when Prometheus scrapes, by a collector
// registered with Register, using the descriptors in gauges.go.
package telemetry

import (
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
)

// Histogram buckets in seconds (SPEC 24.6).
var (
	httpBuckets      = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60}
	upstreamBuckets  = []float64{0.1, 0.25, 0.5, 1, 2.5, 5, 10, 30, 60, 300}
	operationBuckets = []float64{1, 5, 10, 30, 60, 120, 300, 600, 1800, 3600}
)

var registry = prometheus.NewRegistry()

// Registry is Foreman's own registry, for the /metrics handler.
func Registry() *prometheus.Registry { return registry }

// Register adds a collector, such as the one that reads gauges at scrape
// time (SPEC 24.3).
func Register(c prometheus.Collector) error { return registry.Register(c) }

// Op names an operation in foreman_operation_duration_seconds.
type Op string

// The operations of SPEC 24.6.
const (
	OpStart    Op = "start"
	OpStop     Op = "stop"
	OpRestart  Op = "restart"
	OpSwitch   Op = "switch"
	OpUpdate   Op = "update"
	OpRollback Op = "rollback"
	OpMods     Op = "mods"
	OpRestore  Op = "restore"
	OpSnapshot Op = "snapshot"
	OpImport   Op = "import"
	OpPurge    Op = "purge"
)

// Result is how an operation or a start ended (SPEC 7.13, 24.6).
type Result string

// The results of SPEC 24.6.
const (
	ResultOK      Result = "ok"
	ResultRefused Result = "refused"
	ResultFailed  Result = "failed"
)

// RestartOutcome is how a scheduled restart ended (SPEC 7.12).
type RestartOutcome string

// The outcomes of SPEC 24.6.
const (
	RestartDone      RestartOutcome = "done"
	RestartSkipped   RestartOutcome = "skipped"
	RestartCancelled RestartOutcome = "cancelled"
	RestartMissed    RestartOutcome = "missed"
)

// SigninReason is why a sign-in was refused.
type SigninReason string

// The reasons of SPEC 24.6.
const (
	SigninPassword      SigninReason = "password"
	SigninRateLimited   SigninReason = "rate-limited"
	SigninBusy          SigninReason = "busy"
	SigninOIDC          SigninReason = "oidc"
	SigninHeaderNetwork SigninReason = "header-network"
)

// APIResult is how an MCP or REST tool call ended.
type APIResult string

// The results of SPEC 24.6 for tool calls.
const (
	APIOK      APIResult = "ok"
	APIRefused APIResult = "refused"
	APIError   APIResult = "error"
)

// Service names an outside service Foreman calls (SPEC 14.10).
type Service string

// The services of SPEC 24.6.
const (
	ServiceModPortal        Service = "mod-portal"
	ServiceFactorioReleases Service = "factorio-releases"
	ServiceDockerHub        Service = "docker-hub"
	ServiceGitHub           Service = "github"
)

// The results of an outside call.
const (
	upstreamOK        = "ok"
	upstreamHTTPError = "http-error"
	upstreamFailed    = "failed"
)

var (
	gameCrashes = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "foreman_game_crashes_total",
		Help: "Game crashes by reason (SPEC 8.7), or unknown.",
	}, []string{"world", "reason"})
	gameStarts = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "foreman_game_starts_total",
		Help: "Starts, restarts and switch starts by result.",
	}, []string{"world", "result"})
	gameOOMKills = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "foreman_game_oom_kills_total",
		Help: "Crashes named out-of-memory (SPEC 8.7).",
	}, []string{"world"})
	scheduledRestarts = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "foreman_scheduled_restarts_total",
		Help: "Scheduled restarts by outcome (SPEC 7.12).",
	}, []string{"outcome"})
	operationDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "foreman_operation_duration_seconds",
		Help:    "Time an operation took, by operation and result.",
		Buckets: operationBuckets,
	}, []string{"op", "result"})
	httpRequests = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "foreman_http_requests_total",
		Help: "HTTP requests by route pattern and status.",
	}, []string{"route", "code"})
	httpDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "foreman_http_request_duration_seconds",
		Help:    "Time to answer an HTTP request, by route pattern.",
		Buckets: httpBuckets,
	}, []string{"route"})
	signinRefused = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "foreman_signin_refused_total",
		Help: "Refused sign-ins by reason.",
	}, []string{"reason"})
	apiCalls = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "foreman_api_calls_total",
		Help: "MCP and REST tool calls by tool, scope and result.",
	}, []string{"tool", "scope", "result"})
	upstreamRequests = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "foreman_upstream_requests_total",
		Help: "Requests to outside services by service and result.",
	}, []string{"service", "result"})
	upstreamDuration = prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Name:    "foreman_upstream_duration_seconds",
		Help:    "Time per request to an outside service.",
		Buckets: upstreamBuckets,
	}, []string{"service"})
	buildInfo = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "foreman_build_info",
		Help: "Always 1, labelled with Foreman's version and commit.",
	}, []string{"version", "commit"})
	startTime = prometheus.NewGauge(prometheus.GaugeOpts{
		Name: "foreman_start_time_seconds",
		Help: "When Foreman started, in seconds since the Unix epoch.",
	})
)

func init() {
	registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		gameCrashes, gameStarts, gameOOMKills, scheduledRestarts, operationDuration,
		httpRequests, httpDuration, signinRefused, apiCalls,
		upstreamRequests, upstreamDuration, buildInfo, startTime,
	)
	// Series without a world label start at 0, so a rate over them works
	// from the first scrape.
	for _, o := range []RestartOutcome{RestartDone, RestartSkipped, RestartCancelled, RestartMissed} {
		scheduledRestarts.WithLabelValues(string(o))
	}
	for _, r := range []SigninReason{SigninPassword, SigninRateLimited, SigninBusy, SigninOIDC, SigninHeaderNetwork} {
		signinRefused.WithLabelValues(string(r))
	}
	for _, s := range []Service{ServiceModPortal, ServiceFactorioReleases, ServiceDockerHub, ServiceGitHub} {
		for _, r := range []string{upstreamOK, upstreamHTTPError, upstreamFailed} {
			upstreamRequests.WithLabelValues(string(s), r)
		}
	}
}

// SetBuild records the running build and its start time, once at startup.
func SetBuild(version, commit string, started time.Time) {
	buildInfo.Reset()
	buildInfo.WithLabelValues(CleanLabel(version), CleanLabel(commit)).Set(1)
	startTime.Set(float64(started.UnixNano()) / 1e9)
}

// ObserveOperation records how long an operation took and how it ended.
func ObserveOperation(op Op, result Result, d time.Duration) {
	operationDuration.WithLabelValues(string(op), string(result)).Observe(d.Seconds())
}

// TimeOperation starts timing op; call the returned function with the
// operation's error when it ends. refused tells a refusal from a failure.
func TimeOperation(op Op, refused func(error) bool) func(error) {
	start := time.Now()
	return func(err error) {
		ObserveOperation(op, ResultOf(err, refused), time.Since(start))
	}
}

// ResultOf maps an operation's error to its result: nil is ok, an error
// refused reports true for is refused, and any other error failed.
func ResultOf(err error, refused func(error) bool) Result {
	switch {
	case err == nil:
		return ResultOK
	case refused != nil && refused(err):
		return ResultRefused
	}
	return ResultFailed
}

// GameStart counts a start, restart or switch start by world id.
func GameStart(world string, result Result) {
	gameStarts.WithLabelValues(world, string(result)).Inc()
}

// GameCrash counts a crash by world id and reason id (SPEC 8.7); an empty
// reason counts as unknown.
func GameCrash(world, reason string) {
	if reason == "" {
		reason = "unknown"
	}
	gameCrashes.WithLabelValues(world, CleanLabel(reason)).Inc()
}

// GameOOMKill counts a crash named out-of-memory by world id.
func GameOOMKill(world string) {
	gameOOMKills.WithLabelValues(world).Inc()
}

// ScheduledRestart counts a scheduled restart's outcome.
func ScheduledRestart(o RestartOutcome) {
	scheduledRestarts.WithLabelValues(string(o)).Inc()
}

// HTTPRequest counts an answered request by the route pattern the router
// matched, or "unmatched", never the path (SPEC 24.10).
func HTTPRequest(route string, code int, d time.Duration) {
	route = CleanLabel(route)
	httpRequests.WithLabelValues(route, strconv.Itoa(code)).Inc()
	httpDuration.WithLabelValues(route).Observe(d.Seconds())
}

// SigninRefused counts a refused sign-in.
func SigninRefused(reason SigninReason) {
	signinRefused.WithLabelValues(string(reason)).Inc()
}

// APICall counts an MCP or REST tool call. Never pass a token or its name.
func APICall(tool, scope string, result APIResult) {
	apiCalls.WithLabelValues(CleanLabel(tool), CleanLabel(scope), string(result)).Inc()
}

func observeUpstream(s Service, result string, d time.Duration) {
	upstreamRequests.WithLabelValues(string(s), result).Inc()
	upstreamDuration.WithLabelValues(string(s)).Observe(d.Seconds())
}
