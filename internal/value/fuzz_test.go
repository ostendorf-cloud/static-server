// SPDX-License-Identifier: Apache-2.0

package value_test

import (
	"strings"
	"testing"

	"github.com/ostendorf-cloud/static-server/internal/token"
	"github.com/ostendorf-cloud/static-server/internal/value"
)

// FuzzParse checks what every accepted value promises: it holds no character
// that is code in HTML, a script or JSON, no marker, and it parses to itself.
func FuzzParse(f *testing.F) {
	for _, seed := range []string{
		"", "https://example.com", "https://example.com/a?b=c", "/app", "/a/../b", "Hello (World)",
		"https://ex\x00ample.com", "https://example.com/%2e%2e", "https://__ss_x__.invalid", "<script>",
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
		if strings.ContainsAny(got, "<>\"'`\\&${};\r\n\t\x00%") {
			t.Fatalf("%s accepted %q as %q, which holds a character that is code somewhere", typ, in, got)
		}
		if token.ContainsMarker(got) {
			t.Fatalf("%s accepted %q as %q, which holds the marker", typ, in, got)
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
