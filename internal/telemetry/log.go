package telemetry

import (
	"bytes"
	"context"
	"encoding"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"reflect"
)

// NewLogHandler returns a JSON handler, or a key=value text handler when
// text is set, that cleans every value before it is written: the message,
// keys, strings, errors and values inside groups (SPEC 15.1, 15.4). A
// LogValuer such as secret.Secret is resolved first, so it stays redacted.
func NewLogHandler(w io.Writer, text bool, opts *slog.HandlerOptions) slog.Handler {
	if text {
		return &cleanHandler{next: slog.NewTextHandler(w, opts), text: true}
	}
	return &cleanHandler{next: slog.NewJSONHandler(w, opts)}
}

type cleanHandler struct {
	next slog.Handler
	text bool
}

func (h *cleanHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.next.Enabled(ctx, l)
}

func (h *cleanHandler) Handle(ctx context.Context, r slog.Record) error {
	out := slog.NewRecord(r.Time, r.Level, cleanText(r.Message), r.PC)
	r.Attrs(func(a slog.Attr) bool {
		out.AddAttrs(h.attr(a))
		return true
	})
	return h.next.Handle(ctx, out)
}

func (h *cleanHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &cleanHandler{next: h.next.WithAttrs(h.attrs(attrs)), text: h.text}
}

func (h *cleanHandler) WithGroup(name string) slog.Handler {
	return &cleanHandler{next: h.next.WithGroup(cleanText(name)), text: h.text}
}

func (h *cleanHandler) attrs(as []slog.Attr) []slog.Attr {
	out := make([]slog.Attr, len(as))
	for i, a := range as {
		out[i] = h.attr(a)
	}
	return out
}

func (h *cleanHandler) attr(a slog.Attr) slog.Attr {
	return slog.Attr{Key: cleanText(a.Key), Value: h.value(a.Value.Resolve())}
}

func (h *cleanHandler) value(v slog.Value) slog.Value {
	switch v.Kind() {
	case slog.KindString:
		return slog.StringValue(cleanText(v.String()))
	case slog.KindGroup:
		return slog.GroupValue(h.attrs(v.Group())...)
	case slog.KindAny:
		return h.anyValue(v.Any())
	}
	return v
}

// anyValue writes a value the way the wrapped handler would, then cleans
// what it wrote.
func (h *cleanHandler) anyValue(x any) slog.Value {
	switch t := x.(type) {
	case error:
		return slog.StringValue(cleanText(t.Error()))
	case []byte:
		return slog.StringValue(cleanText(string(t)))
	}
	if h.text {
		if m, ok := x.(encoding.TextMarshaler); ok {
			if b, err := m.MarshalText(); err == nil {
				return slog.StringValue(cleanText(string(b)))
			}
		}
		return slog.StringValue(cleanText(printed(x)))
	}
	b, err := json.Marshal(x)
	if err != nil {
		return slog.StringValue(cleanText(printed(x)))
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var doc any
	if dec.Decode(&doc) != nil {
		return slog.StringValue(cleanText(string(b)))
	}
	cleaned, changed := cleanJSON(doc)
	if !changed {
		return slog.AnyValue(x)
	}
	out, err := json.Marshal(cleaned)
	if err != nil {
		return slog.StringValue(cleanText(string(b)))
	}
	return slog.AnyValue(json.RawMessage(out))
}

// printed writes x with %+v, except a struct that does not print itself:
// that is written as its type name, because %+v prints a struct's
// unexported fields without calling their methods, so a secret.Secret held
// in one would be written in full (SPEC 14.8).
func printed(x any) string {
	switch x.(type) {
	case fmt.Formatter, fmt.Stringer:
		return fmt.Sprintf("%+v", x)
	}
	t := reflect.TypeOf(x)
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t != nil && t.Kind() == reflect.Struct {
		return "<" + t.String() + ">"
	}
	return fmt.Sprintf("%+v", x)
}

// cleanJSON cleans every string and key in a decoded JSON document and
// reports whether any changed.
func cleanJSON(doc any) (any, bool) {
	switch t := doc.(type) {
	case string:
		c := cleanText(t)
		return c, c != t
	case []any:
		changed := false
		for i, e := range t {
			var ch bool
			t[i], ch = cleanJSON(e)
			changed = changed || ch
		}
		return t, changed
	case map[string]any:
		out := make(map[string]any, len(t))
		changed := false
		for k, e := range t {
			ck := cleanText(k)
			ce, ch := cleanJSON(e)
			out[ck] = ce
			changed = changed || ch || ck != k
		}
		return out, changed
	}
	return doc, false
}
