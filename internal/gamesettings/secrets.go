package gamesettings

import (
	"bytes"
	"encoding/json"
)

// SecretKeys are the top-level keys of server-settings.json that hold a
// secret: the game password and the factorio.com sign-in (SPEC 11.4, 14.8).
// They are write-only: never shown, never in a diff value, never in an error.
var SecretKeys = []string{"game_password", "username", "password", "token"}

func isSecretKey(k string) bool { return contains(SecretKeys, k) }

// isSet reports whether a secret key holds a value. An empty string and null
// both mean "not set".
func isSet(n *node) bool {
	return n.kind != kNull && (n.kind != kString || n.str != "")
}

// lastMember returns the last member called key, which is the one the game
// reads when a key repeats.
func lastMember(n *node, key string) *member {
	for i := len(n.members) - 1; i >= 0; i-- {
		if n.members[i].key == key {
			return &n.members[i]
		}
	}
	return nil
}

// StripSecrets removes every secret key from b so a raw editor never sees
// one. Everything else keeps its text, order and layout. set holds true for
// each secret key that had a value, so a form can say "a password is set".
// Input that is not one JSON object yields nil and an empty set: callers
// validate first, and showing unparsed text could show a secret.
func StripSecrets(b []byte) (stripped []byte, set map[string]bool) {
	set = map[string]bool{}
	if len(b) > MaxBytes {
		return nil, set
	}
	root, fe := parse(b)
	if fe != nil {
		return nil, set
	}
	for _, k := range SecretKeys {
		if m := lastMember(root, k); m != nil && isSet(m.node) {
			set[k] = true
		}
	}
	return rebuild(b, root, func(m member) bool { return !isSecretKey(m.key) }), set
}

// StripSecretsKeepLines is StripSecrets for text an admin typed and is
// shown again: each secret member gives way to the line breaks it spanned,
// so every other line keeps its number and an error can still name it.
// removed is true when a secret member was taken out. Input that is not
// one JSON object yields nil.
func StripSecretsKeepLines(b []byte) (out []byte, removed bool) {
	if len(b) > MaxBytes {
		return nil, false
	}
	root, fe := parse(b)
	if fe != nil {
		return nil, false
	}
	var buf bytes.Buffer
	buf.Write(b[:root.start+1])
	rest := root.start + 1
	first := true
	for _, m := range root.members {
		rest = m.node.end
		if isSecretKey(m.key) {
			buf.Write(lineBreaks(b[m.lead:m.node.end]))
			removed = true
			continue
		}
		seg := b[m.lead:m.keyStart]
		if i := bytes.IndexByte(seg, ','); i >= 0 {
			buf.Write(lineBreaks(seg[:i]))
			seg = seg[i+1:]
		}
		if !first {
			buf.WriteByte(',')
		}
		first = false
		buf.Write(seg)
		buf.Write(b[m.keyStart:m.node.end])
	}
	buf.Write(b[rest:])
	return buf.Bytes(), removed
}

// MayNameSecret reports whether text that is not JSON may hold a secret, so
// it must not be shown again: a secret key's name appears anywhere in it,
// in any case and quoted or not, since broken text need not quote a key
// the usual way; or it holds a \u escape, which could spell one.
func MayNameSecret(b []byte) bool {
	if bytes.Contains(b, []byte(`\u`)) {
		return true
	}
	lower := bytes.ToLower(b)
	for _, k := range SecretKeys {
		if bytes.Contains(lower, []byte(k)) {
			return true
		}
	}
	return false
}

func lineBreaks(b []byte) []byte {
	return bytes.Repeat([]byte{'\n'}, bytes.Count(b, []byte{'\n'}))
}

// MergeSecrets puts back into edited every secret key that current has a
// value for and edited lacks, so saving what StripSecrets produced keeps the
// secrets. A secret key present in edited wins, which is how an admin sets,
// changes or clears one (an empty string clears it). Restored keys go at the
// end of the object. If edited is returned unchanged it is because nothing
// needed restoring or because either input is not one JSON object; Validate
// the edit first.
func MergeSecrets(edited, current []byte) []byte {
	if len(edited) > MaxBytes || len(current) > MaxBytes {
		return edited
	}
	cur, fe := parse(current)
	if fe != nil {
		return edited
	}
	ed, fe := parse(edited)
	if fe != nil {
		return edited
	}
	var add []keyValue
	for _, k := range SecretKeys {
		m := lastMember(cur, k)
		if m == nil || !isSet(m.node) || lastMember(ed, k) != nil {
			continue
		}
		add = append(add, keyValue{k, compact(current[m.valStart:m.node.end])})
	}
	return appendMembers(edited, ed, add)
}

func compact(raw []byte) []byte {
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return raw
	}
	return buf.Bytes()
}
