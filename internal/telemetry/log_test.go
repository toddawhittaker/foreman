package telemetry

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/secret"
)

const esc = "\x1b[31m"

func logLine(t *testing.T, text bool, do func(*slog.Logger)) string {
	t.Helper()
	var buf bytes.Buffer
	do(slog.New(NewLogHandler(&buf, text, nil)))
	return buf.String()
}

func assertClean(t *testing.T, line string) {
	t.Helper()
	if strings.ContainsAny(line, "\x1b\u202e\u0085") || strings.Contains(line, `\u001b`) || strings.Contains(line, `\x1b`) {
		t.Errorf("line still holds a control character: %q", line)
	}
	if !strings.Contains(line, "\ufffd") {
		t.Errorf("line has no U+FFFD in place of the control: %q", line)
	}
	if strings.Count(line, "\n") != 1 {
		t.Errorf("not one line: %q", line)
	}
}

func TestLogHandlerCleansValuesInBothFormats(t *testing.T) {
	for _, text := range []bool{false, true} {
		line := logLine(t, text, func(l *slog.Logger) { l.Info("player joined", "player", "bob"+esc+"red") })
		assertClean(t, line)
		if !strings.Contains(line, "bob\ufffd[31mred") {
			t.Errorf("text=%v: name not cleaned in place: %q", text, line)
		}
	}
}

func TestLogHandlerCleansTheMessage(t *testing.T) {
	for _, text := range []bool{false, true} {
		line := logLine(t, text, func(l *slog.Logger) { l.Warn("bad\nline" + esc) })
		assertClean(t, line)
	}
}

func TestLogHandlerKeepsSecretsRedacted(t *testing.T) {
	const pw = "hunter2-very-secret"
	for _, text := range []bool{false, true} {
		line := logLine(t, text, func(l *slog.Logger) {
			l.Info("config", "rcon_password", secret.New(pw), slog.Group("g", "token", secret.New(pw)))
			l.With("key", secret.New(pw)).Info("with")
		})
		if strings.Contains(line, pw) {
			t.Errorf("text=%v: a secret was logged: %q", text, line)
		}
		if strings.Count(line, secret.Redacted) != 3 {
			t.Errorf("text=%v: want 3 redacted markers: %q", text, line)
		}
	}
}

// A struct holding a secret in an unexported field: %+v would print the
// field without calling its methods, so the handler must not use it.
type launchLike struct {
	image  string
	rconPW secret.Secret
	Ch     chan int // exported, so json.Marshal fails and reaches the fallback
}

func TestLogHandlerNeverPrintsAStructsHiddenSecret(t *testing.T) {
	const pw = "hunter2-hidden-field"
	v := launchLike{image: "factorio", rconPW: secret.New(pw), Ch: make(chan int)}
	for _, text := range []bool{false, true} {
		line := logLine(t, text, func(l *slog.Logger) { l.Info("launch", "spec", v, "ptr", &v) })
		if strings.Contains(line, pw) {
			t.Errorf("text=%v: a hidden secret was logged: %q", text, line)
		}
		if !strings.Contains(line, "<telemetry.launchLike>") {
			t.Errorf("text=%v: want the type name in place of the struct: %q", text, line)
		}
	}
}

func TestLogHandlerCleansErrorsGroupsAndWithAttrs(t *testing.T) {
	for _, text := range []bool{false, true} {
		line := logLine(t, text, func(l *slog.Logger) {
			l.With("path", "/x"+esc).WithGroup("req"+esc).Error("failed",
				"error", errors.New("open \u202efile"),
				slog.Group("inner", "name", "a\x00b"))
		})
		for _, bad := range []string{"\x1b", "\u202e", "\x00", `\u0000`, `\u001b`, `\x1b`, `\x00`} {
			if strings.Contains(line, bad) {
				t.Errorf("text=%v: %q still in %q", text, bad, line)
			}
		}
		// Text repeats the group name before each key in it.
		if want := map[bool]int{false: 4, true: 5}[text]; strings.Count(line, "\uFFFD") != want {
			t.Errorf("text=%v: want %d replacements: %q", text, want, line)
		}
	}
}

func TestLogHandlerJSONStaysJSONWithCoreKeys(t *testing.T) {
	line := logLine(t, false, func(l *slog.Logger) { l.Info("hello", "world", "w1", "error", errors.New("e")) })
	var doc map[string]any
	if err := json.Unmarshal([]byte(line), &doc); err != nil {
		t.Fatalf("not JSON: %v: %q", err, line)
	}
	for _, k := range []string{"time", "level", "msg", "world", "error"} {
		if _, ok := doc[k]; !ok {
			t.Errorf("key %q missing: %q", k, line)
		}
	}
	if doc["error"] != "e" {
		t.Errorf("error = %v", doc["error"])
	}
}

func TestLogHandlerTextIsKeyValue(t *testing.T) {
	line := logLine(t, true, func(l *slog.Logger) { l.Info("hello", "world", "w1") })
	if !strings.Contains(line, "level=INFO") || !strings.Contains(line, "msg=hello") || !strings.Contains(line, "world=w1") {
		t.Errorf("not key=value text: %q", line)
	}
}

func TestLogHandlerCleansStructuredValues(t *testing.T) {
	type item struct{ Name string }
	for _, text := range []bool{false, true} {
		line := logLine(t, text, func(l *slog.Logger) {
			l.Info("list", "names", []string{"ok", "x" + esc}, "item", item{Name: "\u202e"})
		})
		for _, bad := range []string{"\x1b", "\u202e", `\u001b`, `\x1b`} {
			if strings.Contains(line, bad) {
				t.Errorf("text=%v: %q still in %q", text, bad, line)
			}
		}
	}
	// A clean structured value keeps its JSON shape.
	line := logLine(t, false, func(l *slog.Logger) { l.Info("list", "names", []string{"a", "b"}) })
	if !strings.Contains(line, `"names":["a","b"]`) {
		t.Errorf("clean slice changed shape: %q", line)
	}
}
