// SPDX-License-Identifier: Apache-2.0

package settings_test

import (
	"strings"
	"testing"
	"unicode"

	"github.com/ostendorf-cloud/static-server/internal/manifest"
	"github.com/ostendorf-cloud/static-server/internal/settings"
	"github.com/ostendorf-cloud/static-server/internal/token"
)

// FuzzLoad checks that settings built from any environment never hold a value
// that is code in HTML, a script or JSON, and never hold the marker, so that
// substitution cannot start a placeholder or break out of a context.
func FuzzLoad(f *testing.F) {
	f.Add("https://example.com/app", "https://api.example.com", "Example", ":3000")
	f.Add("https://example.com/%2e%2e", "javascript:x", "<b>", "x")
	f.Add("", "https://__ss_origin__.invalid", "\"onload=1", "")
	f.Add("https://example.com", "https://api.example.com", "Müller", ":3000")
	f.Add("https://example.com", "https://api.example.com", "M\u2028ller", ":3000")
	m, err := manifest.Parse(strings.NewReader(spaManifest))
	if err != nil {
		f.Fatal(err)
	}
	f.Fuzz(func(t *testing.T, public, api, owner, listen string) {
		s, err := settings.Load(m, map[string]string{
			"STATIC_SERVER_PUBLIC_URL":  public,
			"STATIC_SERVER_VAR_API_URL": api,
			"STATIC_SERVER_VAR_OWNER":   owner,
			"STATIC_SERVER_LISTEN_ADDR": listen,
		}, settings.Options{})
		if err != nil {
			return
		}
		for name, v := range s.Values {
			if strings.ContainsAny(v, "<>\"'`\\&${};\r\n\t\x00%") || token.ContainsMarker(v) {
				t.Fatalf("value %s = %q is not plain", name, v)
			}
			if strings.ContainsFunc(v, func(c rune) bool {
				return unicode.In(c, unicode.Cc, unicode.Cf, unicode.Zl, unicode.Zp)
			}) {
				t.Fatalf("value %s = %+q has a control or format character", name, v)
			}
		}
		if s.BasePath != "" && !strings.HasPrefix(s.BasePath, "/") || strings.HasSuffix(s.BasePath, "/") {
			t.Fatalf("base path = %q", s.BasePath)
		}
	})
}
