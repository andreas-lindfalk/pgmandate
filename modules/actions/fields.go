package actions

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/andreas-lindfalk/pgmandate/pkg/fault"
)

// Field is a value of an action's payload that an owner wants a reviewer
// to see: where it is, what a person calls it, and optionally where they
// look it up. Nothing that decides reads it (docs/design-reviewing.md).
type Field struct {
	// Path is dotted keys into the payload, such as order.id.
	Path  string `json:"path"`
	Label string `json:"label"`
	// Link is an http(s) URL with one {value}, in its path or its query.
	Link string `json:"link,omitempty"`
}

// Shown is a field as a reviewer sees it on one proposal.
type Shown struct {
	Path  string
	Label string
	// Value is a string as it is, a number as written, and anything else
	// as compact JSON.
	Value string
	// Link is the field's link filled with the value, or empty: for a value
	// that is not a string or a number, or one a path cannot carry.
	Link string
}

const (
	MaxFields     = 50
	maxFieldLabel = 80
	maxFieldLink  = 2000
	placeholder   = "{value}"
)

// The same rules as mandate.valid_field_path and mandate.valid_field_link
// in the database; a test holds them to the same answer.
var (
	fieldPath = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}(\.[A-Za-z_][A-Za-z0-9_]{0,63}){0,7}$`)
	urlChars  = regexp.MustCompile(`^([A-Za-z0-9._~:/?@!$&'()*+,;={}-]|%[0-9A-Fa-f]{2})+$`)
	linkShape = regexp.MustCompile(`^https?://[A-Za-z0-9.-]+(:[0-9]{1,5})?/[^{}#]*\{value\}[^{}#]*$`)
)

// ValidPath says whether a field's path is dotted keys of letters, digits
// and underscores, each starting with a letter or underscore, at most 64
// characters a key and 8 keys deep.
func ValidPath(path string) bool {
	return fieldPath.MatchString(path)
}

// ValidLink says whether a link pattern holds only the characters a URL
// allows (RFC 3986, with % only as an escape of two hex digits), is at most
// 2000 characters, and is an http(s) URL whose host is fixed, with exactly
// one {value} after the first slash that follows the host, and no fragment
// or other braces. The value can then only fall in the path or the query.
func ValidLink(link string) bool {
	return len(link) <= maxFieldLink && urlChars.MatchString(link) && linkShape.MatchString(link)
}

// checkFields trims the fields and holds them to the rules the database
// holds, with messages a person can act on.
func checkFields(fields []Field) ([]Field, error) {
	if len(fields) > MaxFields {
		return nil, fault.New(fault.InvalidArgument, fmt.Sprintf("an action shows at most %d fields", MaxFields))
	}
	out := make([]Field, 0, len(fields))
	seen := map[string]bool{}
	for _, f := range fields {
		f = Field{Path: strings.TrimSpace(f.Path), Label: strings.TrimSpace(f.Label), Link: strings.TrimSpace(f.Link)}
		switch {
		case !ValidPath(f.Path):
			return nil, fault.New(fault.InvalidArgument, fmt.Sprintf("a field's path is dotted keys of letters, digits and underscores, such as order.id: %q", f.Path))
		case seen[f.Path]:
			return nil, fault.New(fault.InvalidArgument, fmt.Sprintf("the field %s is shown twice", f.Path))
		case f.Label == "" || utf8.RuneCountInString(f.Label) > maxFieldLabel:
			return nil, fault.New(fault.InvalidArgument, fmt.Sprintf("the field %s needs a label of at most %d characters", f.Path, maxFieldLabel))
		case f.Link != "" && !ValidLink(f.Link):
			return nil, fault.New(fault.InvalidArgument, fmt.Sprintf("the link of the field %s is an http(s) URL with one {value} in its path or query, after the host, such as https://shop.example/orders/{value}", f.Path))
		}
		seen[f.Path] = true
		out = append(out, f)
	}
	return out, nil
}

// Show reads an action's fields from a payload, in the owner's order. A
// field the payload does not have is left out.
func Show(fields []Field, payload json.RawMessage) []Shown {
	if len(fields) == 0 {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var doc any
	if err := decoder.Decode(&doc); err != nil {
		return nil
	}
	var shown []Shown
	for _, f := range fields {
		value, ok := lookup(doc, strings.Split(f.Path, "."))
		if !ok {
			continue
		}
		s := Shown{Path: f.Path, Label: f.Label}
		linkable := false
		switch v := value.(type) {
		case string:
			s.Value, linkable = v, true
		case json.Number:
			s.Value, linkable = v.String(), true
		default:
			compact, err := json.Marshal(v)
			if err != nil {
				continue
			}
			s.Value = string(compact)
		}
		if linkable && f.Link != "" {
			s.Link, _ = Fill(f.Link, s.Value)
		}
		shown = append(shown, s)
	}
	return shown
}

func lookup(doc any, keys []string) (any, bool) {
	for _, key := range keys {
		object, ok := doc.(map[string]any)
		if !ok {
			return nil, false
		}
		if doc, ok = object[key]; !ok {
			return nil, false
		}
	}
	return doc, true
}

// Fill puts a value into a valid link pattern: encoded as one path segment
// when the placeholder is in the path, as one query value when it is in the
// query. False when the pattern is not valid, or the value cannot be a path
// segment: empty, "." or "..", which a browser reads as a step.
func Fill(pattern, value string) (string, bool) {
	if !ValidLink(pattern) {
		return "", false
	}
	at := strings.Index(pattern, placeholder)
	var encoded string
	if strings.Contains(pattern[:at], "?") {
		encoded = url.QueryEscape(value)
	} else {
		if value == "" || value == "." || value == ".." {
			return "", false
		}
		encoded = url.PathEscape(value)
	}
	return pattern[:at] + encoded + pattern[at+len(placeholder):], true
}
