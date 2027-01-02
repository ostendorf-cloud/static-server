// SPDX-License-Identifier: Apache-2.0

package value_test

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/html"
	"golang.org/x/text/unicode/norm"

	"github.com/ostendorf-cloud/static-server/internal/token"
	"github.com/ostendorf-cloud/static-server/internal/value"
)

// FuzzParse checks what every accepted value promises: it holds no character
// that is code in HTML, a script or JSON, no marker, and it parses to itself.
func FuzzParse(f *testing.F) {
	for _, seed := range []string{
		"", "https://example.com", "https://example.com/a?b=c", "/app", "/a/../b", "Hello (World)",
		"https://ex\x00ample.com", "https://example.com/%2e%2e", "https://__ss_x__.invalid", "<script>",
		"Müller", "Musterstraße 1", "Köln", "Łódź", "Γιώργος Παπαδόπουλος", "١٢", "q\u0308",
		"Ko\u0308ln", "a\u2028b", "a\u202eb", "\xff",
	} {
		f.Add(seed, uint8(0))
		f.Add(seed, uint8(1))
		f.Add(seed, uint8(2))
		f.Add(seed, uint8(3))
	}
	types := []value.Type{value.URL, value.Path, value.Text, "public"}
	f.Fuzz(func(t *testing.T, in string, which uint8) {
		typ := types[int(which)%len(types)]
		var got string
		var err error
		if typ == "public" {
			got, err = value.ParsePublicURL(in)
		} else {
			got, err = value.Parse(typ, in)
		}
		if err != nil {
			return
		}
		// An accepted value is safe where it is used, judged by a parser and not by a list of
		// characters: in a quoted attribute it stays one attribute, in a JSON string it needs no escape.
		z := html.NewTokenizer(strings.NewReader(`<a title="` + got + `" id=z>text</a>`))
		z.Next()
		attrs := map[string]string{}
		for {
			key, val, more := z.TagAttr()
			attrs[string(key)] = string(val)
			if !more {
				break
			}
		}
		if len(attrs) != 2 || attrs["title"] != got || attrs["id"] != "z" {
			t.Fatalf("%s accepted %q as %q, which breaks a quoted attribute: %v", typ, in, got, attrs)
		}
		if quoted, err := json.Marshal(got); err != nil || string(quoted) != `"`+got+`"` {
			t.Fatalf("%s accepted %q as %q, which needs escaping in JSON: %s", typ, in, got, quoted)
		}
		if token.ContainsMarker(got) {
			t.Fatalf("%s accepted %q as %q, which holds the marker", typ, in, got)
		}
		if typ == value.Text {
			checkText(t, in, got)
		} else if strings.ContainsFunc(got, func(c rune) bool { return c > unicode.MaxASCII }) {
			t.Fatalf("%s accepted %q as %q, which is not ASCII", typ, in, got)
		}
		if typ == "public" {
			return
		}
		again, err := value.Parse(typ, got)
		if err != nil || again != got {
			t.Fatalf("%s: %q is not stable: %q, %v", typ, got, again, err)
		}
	})
}

// checkText checks what an accepted text promises beyond the other types, which are plain ASCII.
func checkText(t *testing.T, in, got string) {
	t.Helper()
	if !utf8.ValidString(got) || !norm.NFC.IsNormalString(got) {
		t.Fatalf("text accepted %+q as %+q, which is not UTF-8 in normal form C", in, got)
	}
	if n := utf8.RuneCountInString(got); n > 200 {
		t.Fatalf("text accepted %+q with %d characters", in, n)
	}
	for _, c := range got {
		if unicode.In(c, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp) || strings.ContainsRune("&<>\"'\\`", c) {
			t.Fatalf("text accepted %+q as %+q, which has the character %+q", in, got, c)
		}
	}
}
