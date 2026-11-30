package web

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The MCP and REST answers are pinned (SPEC 21, 23): every tool call and
// every REST request the tests make through call, mcpCall, mcpPost and
// apiReq is recorded, and each test's record must equal the one in
// testdata/mcp_golden.json. A change to any reply text, status or result
// fails here even where the test itself checks less. A test's record is
// sorted, so map order and parallel calls do not move it. After a reply is
// meant to change, run the tests with -update-mcp-golden.
var updateMCPGolden = flag.Bool("update-mcp-golden", false, "rewrite testdata/mcp_golden.json from this run")

const mcpGoldenFile = "testdata/mcp_golden.json"

var mcpGolden struct {
	once sync.Once
	mu   sync.Mutex
	want map[string][]string
	got  map[string][]string
}

// mcpGoldenUnstable names the tests whose replies depend on timing, so
// their record is not compared.
var mcpGoldenUnstable = map[string]bool{
	"TestMCPActionStillRunning":      true,
	"TestMCPActionOutlivesTheClient": true,
	// It polls recent_log until the last line arrives, so how many partial
	// reads it records depends on timing.
	"TestMCPRecentLogKeepsNewest200": true,
}

// The parts of a reply that differ from run to run.
var mcpGoldenMasks = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}(:\d{2}(\.\d+)?)?(Z|[+-]\d{2}:?\d{2}| UTC)?`), "<time>"},
	{regexp.MustCompile(`\d{8}-\d{6}`), "<stamp>"},
	{regexp.MustCompile(`/tmp/[A-Za-z0-9_./-]+`), "<tmp>"},
	{regexp.MustCompile(`127\.0\.0\.1:\d+`), "<addr>"},
	{regexp.MustCompile(`"(confirm_code|expires_at)":"[^"]*"`), `"$1":"<code>"`},
	{regexp.MustCompile(`\\"(confirm_code|expires_at)\\":\\"[^"\\]*\\"`), `\"$1\":\"<code>\"`},
	{regexp.MustCompile(`fmn_[A-Za-z0-9_-]{20,}`), "<secret>"},
	{regexp.MustCompile(`\b[0-9a-f]{16}\b`), "<hexid>"},
	{regexp.MustCompile(`"(\w*bytes)":\d+`), `"$1":<n>`},
	{regexp.MustCompile(`"\s+\d+\.\d{3} `), `"<elapsed> `},
	{regexp.MustCompile(`\d+(\.\d+)? [kMG]?B\b`), "<size>"},
}

func mcpGoldenMask(s string) string {
	for _, m := range mcpGoldenMasks {
		s = m.re.ReplaceAllString(s, m.with)
	}
	return s
}

func mcpGoldenLoad(t *testing.T) {
	mcpGolden.once.Do(func() {
		mcpGolden.want = map[string][]string{}
		mcpGolden.got = map[string][]string{}
		b, err := os.ReadFile(mcpGoldenFile)
		if err != nil {
			if !os.IsNotExist(err) {
				t.Fatal(err)
			}
			return
		}
		if err := json.Unmarshal(b, &mcpGolden.want); err != nil {
			t.Fatal(err)
		}
	})
}

// recordGolden adds one entry to t's record; the first entry of a test
// registers the comparison for when it ends.
func recordGolden(t *testing.T, entry string) {
	t.Helper()
	mcpGoldenLoad(t)
	key := t.Name()
	mcpGolden.mu.Lock()
	_, seen := mcpGolden.got[key]
	mcpGolden.got[key] = append(mcpGolden.got[key], mcpGoldenMask(entry))
	mcpGolden.mu.Unlock()
	if seen {
		return
	}
	t.Cleanup(func() { checkGolden(t, key) })
}

func checkGolden(t *testing.T, key string) {
	mcpGolden.mu.Lock()
	defer mcpGolden.mu.Unlock()
	got := mcpGolden.got[key]
	// A run with -count above 1 compares each round on its own.
	delete(mcpGolden.got, key)
	// The real-game tests (build tag game) talk to a real Factorio, so their
	// replies depend on the game; they are never pinned.
	name := strings.SplitN(key, "/", 2)[0]
	if t.Failed() || t.Skipped() || mcpGoldenUnstable[name] || strings.HasPrefix(name, "TestRealGame") {
		return
	}
	slices.Sort(got)
	if *updateMCPGolden {
		mcpGolden.want[key] = got
		b, err := json.MarshalIndent(mcpGolden.want, "", " ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(mcpGoldenFile, append(b, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, ok := mcpGolden.want[key]
	if !ok {
		t.Errorf("no pinned MCP or REST replies for %s; run with -update-mcp-golden", key)
		return
	}
	if !slices.Equal(got, want) {
		var b strings.Builder
		for _, line := range got {
			if !slices.Contains(want, line) {
				fmt.Fprintf(&b, "\n+ %s", line)
			}
		}
		for _, line := range want {
			if !slices.Contains(got, line) {
				fmt.Fprintf(&b, "\n- %s", line)
			}
		}
		t.Errorf("the MCP or REST replies differ from the pinned ones (+ now, - pinned):%s", b.String())
	}
}

// goldenMaxField is the longest field kept whole; a longer one, such as a
// tool list or a body over the size limit, is kept as its hash.
const goldenMaxField = 2048

// goldenField is v masked, as JSON, or the hash of that when it is long.
func goldenField(v any) any {
	masked := mcpGoldenMask(goldenJSON(v))
	if len(masked) <= goldenMaxField {
		return json.RawMessage(masked)
	}
	return fmt.Sprintf("sha256:%x (%d bytes)", sha256.Sum256([]byte(masked)), len(masked))
}

func goldenJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func recordToolCall(t *testing.T, name string, args map[string]any, res *mcp.CallToolResult) {
	t.Helper()
	var text []string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			text = append(text, tc.Text)
		}
	}
	recordGolden(t, goldenJSON(map[string]any{"tool": name, "args": goldenField(args), "error": res.IsError,
		"text": goldenField(strings.Join(text, "\n")), "out": goldenField(res.StructuredContent)}))
}

// callTool is cs.CallTool with the reply recorded: the result, or the
// protocol error a call the server refuses outright gets.
func callTool(t *testing.T, ctx context.Context, cs *mcp.ClientSession, name string, args map[string]any) (*mcp.CallToolResult, error) {
	t.Helper()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		recordGolden(t, goldenJSON(map[string]any{"tool": name, "args": goldenField(args), "protocol_error": goldenField(err.Error())}))
		return nil, err
	}
	recordToolCall(t, name, args, res)
	return res, nil
}

func recordHTTP(t *testing.T, method, path, body string, status int, header http.Header, reply string) {
	t.Helper()
	recordGolden(t, goldenJSON(map[string]any{"request": method + " " + path, "body": goldenField(body), "status": status,
		"retry_after": header.Get("Retry-After"), "allow": header.Get("Allow"), "reply": goldenField(reply)}))
}
