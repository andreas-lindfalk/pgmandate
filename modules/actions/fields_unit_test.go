package actions

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestShowReadsTheFieldsFromAPayload(t *testing.T) {
	fields := []Field{
		{Path: "order.id", Label: "Order", Link: "https://shop.example/orders/{value}"},
		{Path: "amount", Label: "Amount", Link: "https://shop.example/search?amount={value}"},
		{Path: "missing", Label: "Missing"},
		{Path: "items", Label: "Items", Link: "https://shop.example/items/{value}"},
		{Path: "paid", Label: "Paid"},
		{Path: "note", Label: "Note"},
	}
	payload := json.RawMessage(`{"order":{"id":"A/1 ?#"},"amount":12.50,"items":[1,{"b":2}],"paid":true,"note":null}`)
	require.Equal(t, []Shown{
		{Path: "order.id", Label: "Order", Value: "A/1 ?#", Link: "https://shop.example/orders/A%2F1%20%3F%23"},
		{Path: "amount", Label: "Amount", Value: "12.50", Link: "https://shop.example/search?amount=12.50"},
		{Path: "items", Label: "Items", Value: `[1,{"b":2}]`},
		{Path: "paid", Label: "Paid", Value: "true"},
		{Path: "note", Label: "Note", Value: "null"},
	}, Show(fields, payload), "a number as written, anything else as JSON without a link, a missing field left out")

	require.Nil(t, Show(nil, payload))
	require.Nil(t, Show(fields, json.RawMessage(`not json`)))
	require.Empty(t, Show([]Field{{Path: "order.id.deeper", Label: "X"}}, payload), "a path through a string finds nothing")
}

func TestFillEncodesTheValueForWhereItGoes(t *testing.T) {
	link, ok := Fill("https://shop.example/a/{value}/b", "x/../y")
	require.True(t, ok)
	require.Equal(t, "https://shop.example/a/x%2F..%2Fy/b", link, "one path segment")
	link, ok = Fill("https://shop.example/a?q={value}&r=1", "a&r=2#x y")
	require.True(t, ok)
	require.Equal(t, "https://shop.example/a?q=a%26r%3D2%23x+y&r=1", link, "one query value")
	link, ok = Fill("https://shop.example/a?q={value}", "")
	require.True(t, ok, "an empty query value is still a link")
	require.Equal(t, "https://shop.example/a?q=", link)
	// Found by the fuzzer: a placeholder that is the whole query makes the
	// value a key, and it still adds no parameter.
	link, ok = Fill("http://0/?{value}", "0&a=1")
	require.True(t, ok)
	require.Equal(t, "http://0/?0%26a%3D1", link)
	for _, value := range []string{"", ".", ".."} {
		_, ok := Fill("https://shop.example/a/{value}", value)
		require.False(t, ok, "%q is a step in a path, not a segment", value)
	}
	_, ok = Fill("https://{value}/a", "evil.example")
	require.False(t, ok, "a pattern that is not valid fills nothing")
}

func TestValidLinkAndPath(t *testing.T) {
	for _, link := range []string{
		"https://shop.example/orders/{value}", "http://localhost:8080/{value}", "https://a.b/x?id={value}&y=1", "https://a.b/{value}?x=1",
		"https://shop.example/a%2Fb/{value}", "https://shop.example/~x/(y)/{value}?a=1;b=2",
	} {
		require.True(t, ValidLink(link), link)
	}
	for _, link := range []string{
		"", "https://shop.example/orders", "https://{value}.example/", "https://shop.example:{value}/", "https://u:{value}@shop.example/",
		"https://shop.example?id={value}", "https://shop.example/#{value}", "https://shop.example/{value}#x", "https://shop.example/{value}/{value}",
		"https://shop.example/{{value}}", "ftp://shop.example/{value}", "https://shop.example/ {value}", "https://shöp.example/{value}",
		"HTTPS://shop.example/{value}", "https://shop.example/" + strings.Repeat("a", 2000) + "{value}",
		`https://shop.example/"{value}`, "https://shop.example/<{value}>", `https://shop.example/a\{value}`, "https://shop.example/%zz{value}",
		"https://shop.example/%2{value}", "https://shop.example/a|b/{value}", "https://shop.example/`{value}`",
		`http://0/"{value}`, // found by the fuzzer: a character no URL allows
	} {
		require.False(t, ValidLink(link), link)
	}
	require.True(t, ValidPath("a"))
	require.True(t, ValidPath("_a.b1.c_"))
	require.True(t, ValidPath(strings.Repeat("k", 64)+".x"))
	for _, path := range []string{"", ".", "a.", ".a", "1a", "a-b", "a..b", strings.Repeat("k", 65), "a.b.c.d.e.f.g.h.i", "a b"} {
		require.False(t, ValidPath(path), path)
	}
}

// Whatever the value, a filled link goes to the pattern's scheme and host,
// with no user part, no fragment, and the pattern's path segments and
// query parameters: the value lands where the placeholder was, and nowhere
// else.
func FuzzFillStaysWhereThePatternSays(f *testing.F) {
	for _, seed := range []string{"x", "", ".", "..", "/", "../../admin", "a?b=c#d", "@evil.example", "%2F", "é", "\x00", "a&b=c", "https://evil.example"} {
		f.Add("https://shop.example/a/{value}/b", seed)
		f.Add("https://shop.example/a?q={value}&r=1", seed)
	}
	// What the fuzzer found, kept here as cases rather than as a corpus.
	f.Add(`http://0/"{value}`, "/")
	f.Add("http://0/?{value}", "0")
	f.Fuzz(func(t *testing.T, pattern, value string) {
		filled, ok := Fill(pattern, value)
		if !ok {
			return
		}
		got, err := url.Parse(filled)
		require.NoError(t, err, filled)
		want, err := url.Parse(strings.Replace(pattern, placeholder, "x", 1))
		require.NoError(t, err)
		require.Equal(t, want.Scheme, got.Scheme, filled)
		require.Equal(t, want.Host, got.Host, filled)
		require.Nil(t, got.User, filled)
		require.Empty(t, got.Fragment, filled)
		require.Equal(t, strings.Count(want.EscapedPath(), "/"), strings.Count(got.EscapedPath(), "/"), "the path keeps its segments: %s", filled)
		// The value adds no parameter and no key: & and = are escaped.
		require.Equal(t, strings.Count(want.RawQuery, "&"), strings.Count(got.RawQuery, "&"), "the query keeps its parameters: %s", filled)
		require.Equal(t, strings.Count(want.RawQuery, "="), strings.Count(got.RawQuery, "="), "the query keeps its parameters: %s", filled)
	})
}
