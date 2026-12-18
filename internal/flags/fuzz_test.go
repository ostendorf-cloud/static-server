// SPDX-License-Identifier: Apache-2.0

package flags_test

import (
	"strings"
	"testing"

	"github.com/ostendorf-cloud/static-server/internal/flags"
)

// FuzzParse gives any command line to the parser. It must not panic. What it accepts sets only
// variables of the server, each from a flag that the command line holds, and a variable of the
// manifest only under a name of plain upper case letters, digits and underscores.
func FuzzParse(f *testing.F) {
	f.Add("--listen", ":3000", "site", "")
	f.Add("--var", "api_url=https://api.example.com", "--noindex", "site")
	f.Add("--var", "LISTEN_ADDR=x", "--", "--mode")
	f.Add("-var=a=b", "--var=a=c", "", "\x00")
	f.Add("--deny-source-maps", "--help", "-", "--=")
	known := map[string]bool{}
	for _, m := range flags.Mirrors() {
		known["STATIC_SERVER_"+m.Variable] = true
	}
	f.Fuzz(func(t *testing.T, a, b, c, d string) {
		args := []string{a, b, c, d}
		for _, command := range []string{flags.Serve, flags.Check} {
			result, err := flags.Parse(command, args)
			if err != nil {
				continue
			}
			if result.Dir != "" && !strings.Contains(strings.Join(args, "\x00"), result.Dir) {
				t.Fatalf("%q: the directory %q is no argument", args, result.Dir)
			}
			if result.DenySourceMaps && command != flags.Check {
				t.Fatalf("%q: serve takes the option of check", args)
			}
			for name := range result.Env {
				rest, isVar := strings.CutPrefix(name, "STATIC_SERVER_VAR_")
				switch {
				case isVar:
					if rest == "" || strings.Trim(rest, "ABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_") != "" {
						t.Fatalf("%q: sets %q", args, name)
					}
				case !known[name]:
					t.Fatalf("%q: sets %q, which no flag mirrors", args, name)
				}
			}
		}
	})
}
