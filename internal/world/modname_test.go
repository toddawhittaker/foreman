package world

import (
	"strings"
	"testing"
)

// ValidModName is the guard that keeps a mod's name inside the mods
// folder (SPEC 14): every path in a mod's name is refused.
func TestValidModName(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"", false},
		{strings.Repeat("a", 200), true},
		{strings.Repeat("a", 201), false},
		{".hidden", false},
		{".", false},
		{"..", false},
		{"a..b", false},
		{"a.b", true},
		{"a/b", false},
		{"/a", false},
		{`a\b`, false},
		{"a\x00b", false},
		{"a\nb", false},
		{"a\x7fb", false},
		{"a\u0085b", false},
		{"a�b", false},
		{"a\xffb", false}, // invalid UTF-8 decodes to U+FFFD
		{"Flow Control", true},
		{" spaced ", true},
		{"krastorio2", true},
		{"Ünïcödé", true},
	}
	for _, tc := range tests {
		if got := ValidModName(tc.name); got != tc.want {
			t.Errorf("ValidModName(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}
