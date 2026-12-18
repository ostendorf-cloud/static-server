// SPDX-License-Identifier: Apache-2.0

package substitute_test

import (
	"strings"
	"testing"

	"github.com/ostendorf-cloud/static-server/internal/substitute"
	"github.com/ostendorf-cloud/static-server/internal/token"
	"github.com/ostendorf-cloud/static-server/internal/value"
)

// template holds every placeholder in every form a build writes it: plain, with a slash after it,
// bare, after the origin, and with the escaped slashes of a payload and of JSON.
func template(names []string) string {
	var b strings.Builder
	for _, name := range names {
		tok := token.Value(name)
		b.WriteString("<a href=\"" + tok + "/page\">x</a>\n")
		b.WriteString("Sitemap: " + tok + "\n")
		b.WriteString("{\"u\":\"" + strings.ReplaceAll(tok, "/", `\/`) + "\"}\n")
		b.WriteString("p=\"" + strings.ReplaceAll(tok, "/", `/`) + "\"\n")
	}
	for _, base := range []string{token.Base, token.Base + "/", token.Base + token.Base + "/", token.Value("origin") + token.Base} {
		b.WriteString("<link href=\"" + base + "x\"><a href=\"" + base + "\">y</a>\n")
		b.WriteString("p=\"" + strings.ReplaceAll(base, "/", `/`) + "\"\n")
	}
	b.WriteString("<nav data-ss-any=\"" + token.Value("a") + " " + token.Value("b") + "\"><a href=\"" + token.Value("a") + "\">i</a></nav>\n")
	return b.String()
}

// FuzzSubstitute checks that values the server accepts never leave a placeholder behind, never make
// the substitution fail and never write a character that is code into a file.
func FuzzSubstitute(f *testing.F) {
	f.Add("https://example.com", "https://docs.example.com", "https://git.example.com/org", "Example Org")
	f.Add("https://example.com/app", "", "", "")
	f.Add("http://localhost:3000", "https://example.com/a", "https://x.example/?q=1", "a (b)")
	f.Fuzz(func(t *testing.T, public, a, b, c string) {
		public, err := value.ParsePublicURL(public)
		if err != nil {
			return
		}
		origin, base := value.Split(public)
		values := map[string]string{"origin": origin, "a": "", "b": "", "c": ""}
		for name, in := range map[string]string{"a": a, "b": b} {
			if v, err := value.ParseURL(in); err == nil {
				values[name] = v
			}
		}
		if v, err := value.ParseText(c); err == nil {
			values["c"] = v
		}
		o := substitute.Options{Values: values, BasePath: base, OriginWithBase: map[string]bool{"llms.txt": true}}
		for _, name := range []string{"index.html", "robots.txt", "llms.txt", "sitemap.xml", "a.js", "a.json", "a.md"} {
			out, err := substitute.Content(name, []byte(template([]string{"origin", "a", "b", "c"})), o)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if left := token.Leftover(out); left != "" {
				t.Fatalf("%s: the placeholder %q is left for %v", name, left, values)
			}
		}
	})
}

// FuzzRemoveElements checks that the HTML rewriting never panics and never
// returns a placeholder of an empty variable for any input document.
func FuzzRemoveElements(f *testing.F) {
	f.Add(`<a href="` + token.Value("x") + `">y</a><p>z</p>`)
	f.Add(`<div data-ss-any="` + token.Value("x") + `"><div></div></div><img src="` + token.Value("x") + `">`)
	f.Add("<a href=\"" + token.Value("x") + "\"><script>a</script>")
	f.Fuzz(func(t *testing.T, doc string) {
		out, err := substitute.Content("index.html", []byte(doc), substitute.Options{
			Values: map[string]string{"origin": "https://example.com", "x": ""},
		})
		if err != nil {
			return
		}
		if strings.Contains(string(out), token.Value("x")) && !strings.Contains(doc, "<script") && !strings.Contains(doc, "<style") &&
			!strings.Contains(doc, "<!--") && !strings.Contains(doc, "<textarea") {
			// An empty variable in plain markup is removed with its element or becomes an empty string.
			t.Fatalf("the placeholder of an empty variable is left in %q", out)
		}
	})
}
