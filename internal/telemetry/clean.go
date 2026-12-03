package telemetry

import (
	"strings"
	"unicode/utf8"
)

// MaxLabelBytes is the longest label value from outside Foreman (SPEC 24.9).
const MaxLabelBytes = 64

// CleanLabel makes text from outside Foreman safe as a label value
// (SPEC 24.9): controls, bidirectional controls and invalid UTF-8 become
// U+FFFD, and the result is cut to MaxLabelBytes at a character boundary.
// An empty result means the series is left out. The library panics on
// invalid UTF-8, so every outside value passes through here.
func CleanLabel(s string) string {
	s = cleanText(s)
	if len(s) <= MaxLabelBytes {
		return s
	}
	cut := MaxLabelBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// cleanText replaces every C0 and C1 control, DEL, Unicode bidirectional
// control and invalid UTF-8 byte with U+FFFD (SPEC 15.4, 24.9).
func cleanText(s string) string {
	if isClean(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s) + 8)
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if (r == utf8.RuneError && size == 1) || unsafeRune(r) {
			b.WriteRune(utf8.RuneError)
		} else {
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return b.String()
}

// isClean is the common case without an allocation.
func isClean(s string) bool {
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			if c < 0x20 || c == 0x7f {
				return false
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if (r == utf8.RuneError && size == 1) || unsafeRune(r) {
			return false
		}
		i += size
	}
	return true
}

func unsafeRune(r rune) bool {
	switch {
	case r < 0x20, r >= 0x7f && r <= 0x9f:
		return true
	case r == 0x061c, r == 0x200e, r == 0x200f:
		return true
	case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069:
		return true
	}
	return false
}
