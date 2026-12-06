package web

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/toddawhittaker/foreman/internal/auth"
	"github.com/toddawhittaker/foreman/internal/store"
	"github.com/toddawhittaker/foreman/internal/telemetry"
	"github.com/toddawhittaker/foreman/internal/version"
)

// PathMCP is the MCP endpoint (SPEC 21.1).
const PathMCP = "/mcp"

// mcpMaxBody caps an /mcp request body (SPEC 14.19); limitBody applies it.
const mcpMaxBody = 4 << 20

// mcpWriteTime is how long an /mcp answer may take to write: an action
// waits up to mcpActionWait, plus room for the answer (SPEC 21.5).
const mcpWriteTime = mcpActionWait + 15*time.Second

// mcpFaultText starts the tool error for a fault Foreman cannot word,
// which toolCallResult counts as an error rather than a refusal.
const mcpFaultText = "foreman could not "

// isFaultText reports whether a tool error's text is mcpFail's, Foreman's
// own fault: the REST API answers it 500 and telemetry counts it as an
// error (SPEC 23.5, 24.9). The match is case-sensitive, so a refusal
// Foreman words itself, such as "Foreman could not reach the game over
// RCON", stays a refusal.
func isFaultText(text string) bool { return strings.HasPrefix(text, mcpFaultText) }

// mcpFault is the tool error for a fault Foreman cannot word, said only in
// general terms; mcpFail and mcpWorldFail give it.
func mcpFault(what string) error {
	return errors.New(mcpFaultText + what + "; the reason is in its log")
}

// mcpTokenKey holds the request's API token in the SDK's TokenInfo.
const mcpTokenKey = "foreman_token"

// mcpRoutes adds the MCP endpoint (SPEC 21), the REST API (SPEC 23) and
// /metrics (SPEC 24.2), which share one set of token checks and so one
// budget per token and per address (SPEC 23.9). Each /mcp request passes, in order: MCP on (403), no
// foreign Origin (403), POST only (405), the shared checks of tokenChecks,
// a scope on the read, operate and admin ladder (403), and one JSON-RPC
// message per body (400).
// Nothing here reads a cookie or a trusted header (SPEC 14.19).
func (s *server) mcpRoutes() {
	servers := s.mcpServers()
	sdk := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		return servers[mcpRequestToken(mcpauth.TokenInfoFromContext(r.Context())).Scope]
	}, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
		// mcpOrigin covers DNS rebinding, and a proxy on the same host would
		// trip the SDK's own check. limitBody caps the body.
		DisableLocalhostProtection: true,
	})
	shared := s.tokenChecks()
	checks := func(next http.Handler) http.Handler { return shared(ladderScope(next)) }
	inner := checks(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !oneMessage(w, r) {
			return
		}
		sdk.ServeHTTP(w, r)
	}))
	s.mux.HandleFunc(PathMCP, func(w http.ResponseWriter, r *http.Request) {
		if !s.accessGate(w, r, mcpAccess) {
			return
		}
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", http.MethodPost)
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}
		inner.ServeHTTP(w, r)
	})
	s.apiRoutes(checks, sdk, servers)
	s.metricsRoutes(shared)
}

// tokenChecks builds the checks a token request passes after its path's own
// gate: the per-address failure limit (429), the bearer token (401), the
// per-token limits (429), the whole body read (413, 400) and the token
// checked again once the body is in. mcpRoutes calls it once, so /mcp,
// /api/ and /metrics share its limiters (SPEC 23.9). The wrapped handler
// gets the body back unread.
func (s *server) tokenChecks() func(http.Handler) http.Handler {
	limits := auth.NewTokenLimiter(s.now)
	addrs := auth.NewAddrLimiter(s.now)
	bearer := mcpauth.RequireBearerToken(s.mcpVerifier(s.tokens, addrs), &mcpauth.RequireBearerTokenOptions{
		// Foreman's own state check decides expiry, by its own clock.
		AllowMissingExpiration: true,
	})
	return func(next http.Handler) http.Handler {
		checked := bearer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tok := mcpRequestToken(mcpauth.TokenInfoFromContext(r.Context()))
			release, wait, ok := limits.Acquire(tok.ID)
			if !ok {
				tooMany(w, wait, "Too many requests for this token.")
				return
			}
			defer release()
			// The server's write timeout is shorter than an action's wait
			// (SPEC 21.5).
			if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(mcpWriteTime)); err != nil {
				s.log.Error("lift the MCP write deadline", "error", err)
			}
			if !readBody(w, r) {
				return
			}
			// The body may have taken a while: a revoke made meanwhile counts
			// (SPEC 12.10, "takes effect at once").
			if err := s.tokens.Recheck(r.Context(), tok.ID); err != nil {
				s.refuseToken(w, err)
				return
			}
			next.ServeHTTP(w, r)
		}))
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if ok, wait := addrs.Allow(auth.ClientAddr(r, s.cfg.TrustedProxies)); !ok {
				tooMany(w, wait, "Too many failed token checks from this address.")
				return
			}
			checked.ServeHTTP(w, r)
		})
	}
}

// ladderScope refuses a token whose scope is off the read, operate and
// admin ladder: a metrics token reads only /metrics (SPEC 24.2). It runs
// after tokenChecks, so the request counts toward the token's limits.
func ladderScope(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := mcpRequestToken(mcpauth.TokenInfoFromContext(r.Context()))
		if !auth.ScopeIncludes(tok.Scope, auth.ScopeRead) {
			http.Error(w, "This token's scope reads only /metrics.", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// mcpOrigin reports whether a request's Origin may reach /mcp: none, or
// exactly FOREMAN_PUBLIC_URL's. Go's cross-origin check accepts an Origin
// equal to Host, which a DNS rebinding page can fake (SPEC 14.19); MCP
// clients send no Origin.
func (s *server) mcpOrigin(r *http.Request) bool {
	origin, sent := r.Header["Origin"]
	if !sent {
		return true
	}
	pub := s.cfg.PublicOrigin()
	return pub != "" && len(origin) == 1 && origin[0] == pub
}

func tooMany(w http.ResponseWriter, wait time.Duration, text string) {
	retryAfter(w, wait)
	http.Error(w, text, http.StatusTooManyRequests)
}

// readBody reads the whole body, so a slow one ends before the token's
// second check, and puts it back. It reports whether the request may go on.
func readBody(w http.ResponseWriter, r *http.Request) bool {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			http.Error(w, "The request body is too large.", http.StatusRequestEntityTooLarge)
			return false
		}
		http.Error(w, "The request body could not be read.", http.StatusBadRequest)
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	return true
}

// oneMessage refuses a JSON-RPC batch, which the SDK still accepts from
// older protocol versions (SPEC 14.19). readBody has already read the body
// into memory, so this read cannot fail.
func oneMessage(w http.ResponseWriter, r *http.Request) bool {
	body, _ := io.ReadAll(r.Body)
	if t := bytes.TrimLeft(body, " \t\r\n"); len(t) > 0 && t[0] == '[' {
		http.Error(w, "Send one JSON-RPC message per request; batches are refused.", http.StatusBadRequest)
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	return true
}

// tokenRefusal turns a token check's error into the SDK's: an unknown token
// is a plain invalid token, an expired or revoked one names its state
// (SPEC 14.19), and a store failure is logged and not described.
func (s *server) tokenRefusal(err error) error {
	switch {
	case errors.Is(err, auth.ErrTokenUnknown):
		return mcpauth.ErrInvalidToken
	case errors.Is(err, auth.ErrTokenExpired):
		return fmt.Errorf("%w: this token has expired; its owner can renew it on Foreman's API tokens page", mcpauth.ErrInvalidToken)
	case errors.Is(err, auth.ErrTokenRevoked):
		return fmt.Errorf("%w: this token has been revoked; make a new one", mcpauth.ErrInvalidToken)
	}
	s.log.Error("check an API token", "error", err)
	return errors.New("the token could not be checked")
}

// refuseToken answers a request whose token failed the check after its body
// was read, as the bearer check would have answered it.
func (s *server) refuseToken(w http.ResponseWriter, err error) {
	refusal := s.tokenRefusal(err)
	if errors.Is(refusal, mcpauth.ErrInvalidToken) {
		http.Error(w, refusal.Error(), http.StatusUnauthorized)
		return
	}
	http.Error(w, refusal.Error(), http.StatusInternalServerError)
}

// mcpVerifier checks a bearer token when the request arrives; the handler
// checks it again once the body is read. A call already running when its
// token is revoked may finish, and every later request is refused. An
// unknown token gets a plain 401; an expired or revoked one a
// 401 naming its state (SPEC 14.19). A working token clears the address's
// failures.
func (s *server) mcpVerifier(tokens *auth.APITokens, addrs *auth.AddrLimiter) mcpauth.TokenVerifier {
	return func(ctx context.Context, secret string, r *http.Request) (*mcpauth.TokenInfo, error) {
		tok, err := tokens.Check(ctx, secret)
		if err != nil {
			return nil, s.tokenRefusal(err)
		}
		addrs.Succeed(auth.ClientAddr(r, s.cfg.TrustedProxies))
		return &mcpauth.TokenInfo{Scopes: []string{tok.Scope}, UserID: fmt.Sprint(tok.UserID),
			Extra: map[string]any{mcpTokenKey: tok}}, nil
	}
}

// mcpRequestToken returns the token the verifier stored, or a zero token,
// whose scope picks no server.
func mcpRequestToken(ti *mcpauth.TokenInfo) store.APIToken {
	if ti == nil {
		return store.APIToken{}
	}
	tok, _ := ti.Extra[mcpTokenKey].(store.APIToken)
	return tok
}

// mcpServers builds one server per scope, so a client is listed only its
// scope's tools and any other is unknown (SPEC 21.3). The admin server adds
// the admin tools (SPEC 21.7).
func (s *server) mcpServers() map[string]*mcp.Server {
	v := version.Get()
	impl := &mcp.Implementation{Name: "foreman", Version: cmp.Or(v.Version, v.Commit, "dev")}
	out := map[string]*mcp.Server{}
	for _, scope := range []string{auth.ScopeRead, auth.ScopeOperate, auth.ScopeAdmin} {
		srv := mcp.NewServer(impl, nil)
		s.addReadTools(srv)
		if auth.ScopeIncludes(scope, auth.ScopeOperate) {
			s.addActionTools(srv)
		}
		if scope == auth.ScopeAdmin {
			s.addAdminTools(srv)
		}
		out[scope] = srv
	}
	for scope, tools := range apiToolLists(out) {
		known := map[string]bool{}
		for _, t := range tools {
			known[t.Name] = true
		}
		out[scope].AddReceivingMiddleware(countToolCalls(scope, known))
	}
	return out
}

// countToolCalls counts each tools/call by tool, scope and result in
// foreman_api_calls_total. REST calls run through the same servers, so they
// count here too (SPEC 23.2). A name the scope does not list counts as
// "unknown", so a client cannot make up label values (SPEC 24.9). The token
// and its name are never a label (SPEC 24.11).
func countToolCalls(scope string, known map[string]bool) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method != "tools/call" {
				return next(ctx, method, req)
			}
			fault := new(atomic.Bool)
			res, err := next(context.WithValue(ctx, callFaultKey{}, fault), method, req)
			tool := "unknown"
			if p, ok := req.GetParams().(*mcp.CallToolParamsRaw); ok && known[p.Name] {
				tool = p.Name
			}
			telemetry.APICall(tool, scope, toolCallResult(res, err, fault.Load()))
			return res, err
		}
	}
}

// callFaultKey holds, in a tool call's context, whether the call ended in
// Foreman's own fault that its answer does not word as mcpFail's.
type callFaultKey struct{}

// markFault records that the tool call in ctx ended in Foreman's own fault,
// for a tool that answers with an outcome rather than through mcpFail, such
// as an action whose operation failed with a fault (SPEC 24.6).
func markFault(ctx context.Context) {
	if f, ok := ctx.Value(callFaultKey{}).(*atomic.Bool); ok {
		f.Store(true)
	}
}

// toolCallResult sorts a call's end: Foreman's own fault is an error; any
// other refusal, by the SDK or by the tool, and an action that finished
// without working, as the REST API's 422 answers it, is refused. faulted
// says a tool marked the call with markFault.
func toolCallResult(res mcp.Result, err error, faulted bool) telemetry.APIResult {
	if err != nil {
		if rpc, ok := errors.AsType[*jsonrpc.Error](err); ok && rpc.Code != jsonrpc.CodeInternalError {
			return telemetry.APIRefused
		}
		return telemetry.APIError
	}
	if faulted {
		return telemetry.APIError
	}
	r, ok := res.(*mcp.CallToolResult)
	if !ok {
		return telemetry.APIOK
	}
	if !r.IsError {
		if raw, ok := r.StructuredContent.(json.RawMessage); ok && actionRefused(raw) {
			return telemetry.APIRefused
		}
		return telemetry.APIOK
	}
	for _, c := range r.Content {
		if t, ok := c.(*mcp.TextContent); ok && isFaultText(t.Text) {
			return telemetry.APIError
		}
	}
	return telemetry.APIRefused
}
