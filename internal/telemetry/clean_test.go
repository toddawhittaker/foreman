package telemetry

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCleanLabel(t *testing.T) {
	const fffd = "\ufffd"
	tests := []struct {
		name, in, want string
	}{
		{"plain", "Alice_01", "Alice_01"},
		{"empty", "", ""},
		{"escape sequence", "bob\x1b[31mred", "bob" + fffd + "[31mred"},
		{"newline and tab", "a\nb\tc", "a" + fffd + "b" + fffd + "c"},
		{"nul", "a\x00b", "a" + fffd + "b"},
		{"del", "a\x7fb", "a" + fffd + "b"},
		{"c1 control", "a\u0085b\u009bc", "a" + fffd + "b" + fffd + "c"},
		{"bidi override", "evil\u202egnp.exe", "evil" + fffd + "gnp.exe"},
		{"bidi isolates and marks", "\u2066x\u2069\u200e\u200f\u061c", fffd + "x" + fffd + fffd + fffd + fffd},
		{"invalid utf-8", "ok\xffno\xc3", "ok" + fffd + "no" + fffd},
		{"non-latin kept", "Ünïcødé 名前", "Ünïcødé 名前"},
		{"zero width joiner kept", "a\u200db", "a\u200db"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := CleanLabel(tc.in); got != tc.want {
				t.Errorf("CleanLabel(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestCleanLabelCutsAtRuneBoundary(t *testing.T) {
	// 63 bytes then a three-byte rune: the rune does not fit and is dropped.
	in := strings.Repeat("a", 63) + "名" + "tail"
	got := CleanLabel(in)
	if got != strings.Repeat("a", 63) {
		t.Errorf("got %q (%d bytes), want 63 a's", got, len(got))
	}
	// A replacement rune made by cleaning counts towards the limit too.
	got = CleanLabel(strings.Repeat("a", 62) + "\x1b")
	if len(got) > MaxLabelBytes || !utf8.ValidString(got) || got != strings.Repeat("a", 62) {
		t.Errorf("got %q (%d bytes)", got, len(got))
	}
	if got := CleanLabel(strings.Repeat("x", 64)); len(got) != 64 {
		t.Errorf("64 bytes cut to %d", len(got))
	}
	for _, s := range []string{strings.Repeat("é", 50), strings.Repeat("\xff", 40)} {
		got := CleanLabel(s)
		if len(got) > MaxLabelBytes || !utf8.ValidString(got) {
			t.Errorf("CleanLabel(%q) = %q, %d bytes", s, got, len(got))
		}
	}
}

func TestCleanTextHasNoCap(t *testing.T) {
	long := strings.Repeat("b", 500)
	if got := cleanText(long); got != long {
		t.Errorf("cleanText cut a long value to %d bytes", len(got))
	}
}
