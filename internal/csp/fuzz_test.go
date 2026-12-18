// SPDX-License-Identifier: Apache-2.0

package csp_test

import (
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/ostendorf-cloud/static-server/internal/csp"
)

// inlineCode lists the text of every inline script and inline style that the HTML parser sees. It
// does not use the tokenizer of the code under test, so a script that the tokenizer misses is found.
func inlineCode(doc *html.Node) []string {
	var out []string
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && (n.Data == "script" || n.Data == "style") {
			external := false
			for _, a := range n.Attr {
				if n.Data == "script" && a.Key == "src" && strings.TrimSpace(a.Val) != "" {
					external = true
				}
			}
			var text strings.Builder
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				if c.Type == html.TextNode {
					text.WriteString(c.Data)
				}
			}
			if !external && strings.TrimSpace(text.String()) != "" {
				out = append(out, text.String())
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return out
}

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
		parsed, err := html.Parse(strings.NewReader(doc))
		if err != nil {
			return
		}
		for _, code := range inlineCode(parsed) {
			sum := sha256.Sum256([]byte(code))
			want := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
			if !strings.Contains(policy, want) {
				t.Fatalf("the inline code %q has no hash in the policy of %q", code, doc)
			}
		}
		if got := strings.Count(policy, ";"); got != 12 {
			t.Fatalf("the policy has %d separators, want 12: %s", got, policy)
		}
	})
}
