// Package jsonkeys holds the rule that every key of a JSON text is read
// one way, whoever reads it.
package jsonkeys

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Ambiguous finds, in a JSON text, a key that a reader could take for
// another in the same object: the same key twice, two keys that differ only
// in case, or a key with a letter some decoders fold into ASCII (the long
// s, the Kelvin sign). Many JSON decoders match keys without regard to case
// and keep the first or the last, so a value checked on one key could be
// acted on as the other. The database refuses the case variants in
// payloads too (mandate.keys_unambiguous). A text that is not JSON has no
// such key here; whoever reads it refuses it anyway.
func Ambiguous(raw []byte) (string, bool) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	type frame struct {
		object  bool
		wantKey bool
		keys    map[string]bool
	}
	var stack []*frame
	valueDone := func() {
		if n := len(stack); n > 0 && stack[n-1].object {
			stack[n-1].wantKey = true
		}
	}
	for {
		token, err := decoder.Token()
		if err != nil {
			return "", false
		}
		if delim, ok := token.(json.Delim); ok {
			switch delim {
			case '{':
				stack = append(stack, &frame{object: true, wantKey: true, keys: map[string]bool{}})
			case '[':
				stack = append(stack, &frame{})
			default:
				stack = stack[:len(stack)-1]
				valueDone()
			}
			continue
		}
		if n := len(stack); n > 0 && stack[n-1].object && stack[n-1].wantKey {
			key, _ := token.(string)
			folded := strings.ToLower(key)
			if strings.ContainsAny(key, "ſK") || stack[n-1].keys[folded] {
				return key, true
			}
			stack[n-1].keys[folded] = true
			stack[n-1].wantKey = false
			continue
		}
		valueDone()
	}
}
