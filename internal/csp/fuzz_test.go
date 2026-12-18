// SPDX-License-Identifier: Apache-2.0

package csp_test

import (
	"strings"
	"testing"

	"github.com/ostendorf-cloud/static-server/internal/csp"
)

// FuzzHashInline checks that any document gives a policy that never allows
// inline code without a hash and never breaks out of its directive.
func FuzzHashInline(f *testing.F) {
	f.Add("<script>a()</script>")
	f.Add("<style>p{}</style><p style='a:b'>")
	f.Add("<script src=x>y</script><script>\x00")
	f.Fuzz(func(t *testing.T, doc string) {
		h, err := csp.HashInline(strings.NewReader(doc), true)
		if err != nil {
			return
		}
		policy := csp.Policy(csp.Options{StyleAttributes: true}, h)
		if strings.Contains(policy, "unsafe-inline") || strings.Contains(policy, "unsafe-eval") {
			t.Fatalf("the policy allows unsafe code: %s", policy)
		}
		if got := strings.Count(policy, ";"); got != 12 {
			t.Fatalf("the policy has %d separators, want 12: %s", got, policy)
		}
	})
}
