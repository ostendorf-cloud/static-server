// SPDX-License-Identifier: Apache-2.0

package manifest_test

import (
	"strings"
	"testing"

	"github.com/ostendorf-cloud/static-server/internal/manifest"
)

// FuzzParse checks that the parser never panics and that a manifest it accepts
// passes its own validation and holds no header that the server owns.
func FuzzParse(f *testing.F) {
	for _, seed := range []string{"", full, "mode: [", "a: &a [*a]", "---\n---\n", "variables: {a: {type: url}}", "\x00", "headers: {X-A: b}"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, in string) {
		m, err := manifest.Parse(strings.NewReader(in))
		if err != nil {
			return
		}
		if err := m.Validate(); err != nil {
			t.Fatalf("an accepted manifest fails validation: %v", err)
		}
		for name := range m.Headers {
			switch strings.ToLower(name) {
			case "content-security-policy", "x-robots-tag", "strict-transport-security":
				t.Fatalf("an accepted manifest sets the header %s", name)
			}
		}
	})
}
