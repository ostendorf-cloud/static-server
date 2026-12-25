// SPDX-License-Identifier: Apache-2.0

package csp_test

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ostendorf-cloud/static-server/internal/csp"
)

func hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

func TestBasePolicy(t *testing.T) {
	t.Parallel()
	got := csp.Policy(csp.Options{}, csp.Hashes{})
	want := "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; " +
		"font-src 'self'; worker-src 'self'; manifest-src 'self'; object-src 'none'; frame-ancestors 'none'; " +
		"base-uri 'self'; form-action 'self'"
	if got != want {
		t.Errorf("policy:\n got %s\nwant %s", got, want)
	}
}

func TestPolicyWithOptions(t *testing.T) {
	t.Parallel()
	got := csp.Policy(csp.Options{
		Connect: []string{"https://api.example.com", "http://localhost:8080"}, Img: []string{"https://img.example.com"},
		WASM: true, StyleAttributes: true,
	}, csp.Hashes{Scripts: []string{"'sha256-a'"}, Styles: []string{"'sha256-b'"}, StyleAttrs: []string{"'sha256-c'"}})
	for _, want := range []string{
		"script-src 'self' 'wasm-unsafe-eval' 'sha256-a'",
		"style-src 'self' 'sha256-b'",
		"style-src-attr 'unsafe-hashes' " + hash("") + " 'sha256-c'",
		"img-src 'self' data: https://img.example.com",
		"connect-src 'self' https://api.example.com wss://api.example.com http://localhost:8080 ws://localhost:8080",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("policy %q lacks %q", got, want)
		}
	}
}

func TestPolicyNeverAllowsUnsafeSources(t *testing.T) {
	t.Parallel()
	got := csp.Policy(csp.Options{WASM: true, StyleAttributes: true}, csp.Hashes{Scripts: []string{"'sha256-a'"}})
	for _, bad := range []string{"unsafe-inline", "unsafe-eval", "*", "http:", "https: "} {
		if strings.Contains(strings.ReplaceAll(got, "wasm-unsafe-eval", ""), bad) {
			t.Errorf("policy holds %q: %s", bad, got)
		}
	}
}

func TestHashInline(t *testing.T) {
	t.Parallel()
	doc := `<html><head><script>var a = 1;</script><script src="/x.js"></script><script> </script>` +
		`<style>p{color:red}</style><script>var a = 1;</script></head><body style="color:blue"><p style="margin:0">x</p></body></html>`
	h, err := csp.HashInline(strings.NewReader(doc), true)
	if err != nil {
		t.Fatalf("HashInline: %v", err)
	}
	if len(h.Scripts) != 1 || h.Scripts[0] != hash("var a = 1;") {
		t.Errorf("scripts = %v", h.Scripts)
	}
	if len(h.Styles) != 1 || h.Styles[0] != hash("p{color:red}") {
		t.Errorf("styles = %v", h.Styles)
	}
	if len(h.StyleAttrs) != 2 || h.StyleAttrs[0] != hash("color:blue") {
		t.Errorf("style attributes = %v", h.StyleAttrs)
	}
	h, err = csp.HashInline(strings.NewReader(doc), false)
	if err != nil || len(h.StyleAttrs) != 0 {
		t.Errorf("style attributes without the option = %v, %v", h.StyleAttrs, err)
	}
}

func TestHashInlineRefusesACarriageReturn(t *testing.T) {
	t.Parallel()
	if _, err := csp.HashInline(strings.NewReader("<script>a\r\nb</script>"), false); err == nil {
		t.Error("HashInline accepted a carriage return in an inline script")
	}
}

func TestDocuments(t *testing.T) {
	t.Parallel()
	fsys := fstest.MapFS{
		"index.html":     {Data: []byte("<script>a()</script>")},
		"sub/page.HTML":  {Data: []byte("<p>x</p>")},
		"app.js":         {Data: []byte("a()")},
		"sub/x/index.js": {Data: []byte("a()")},
	}
	docs, err := csp.Documents(fsys, csp.Options{}, all)
	if err != nil {
		t.Fatalf("Documents: %v", err)
	}
	if len(docs) != 2 || !strings.Contains(docs["index.html"].CSP, hash("a()")) || docs["sub/page.HTML"].ETag == "" {
		t.Errorf("documents = %+v", docs)
	}
	if docs["index.html"].ETag == docs["sub/page.HTML"].ETag {
		t.Error("two documents share an ETag")
	}
}

// all serves every file.
func all(string) bool { return true }

func TestDocumentsAllowTheStylesOfTheWholeSite(t *testing.T) {
	t.Parallel()
	fsys := fstest.MapFS{
		"a.html":         {Data: []byte("<style>a{}</style><style>both{}</style><script>a()</script>")},
		"b.html":         {Data: []byte("<style>b{}</style><style>both{}</style>")},
		"plain.html":     {Data: []byte("<p>x</p>")},
		"private/c.html": {Data: []byte("<style>private{}</style>")},
	}
	docs, err := csp.Documents(fsys, csp.Options{}, func(name string) bool { return name != "private/c.html" })
	if err != nil {
		t.Fatalf("Documents: %v", err)
	}
	// Each style once, in the order of the file names, and none of a file that is not served.
	site := []string{hash("a{}"), hash("both{}"), hash("b{}")}
	for name, want := range map[string]csp.Hashes{
		"a.html":     {Scripts: []string{hash("a()")}, Styles: site},
		"b.html":     {Styles: site},
		"plain.html": {Styles: site},
		// A file that is not served keeps its own policy.
		"private/c.html": {Styles: []string{hash("private{}")}},
	} {
		if got := docs[name]; got.CSP != csp.Policy(csp.Options{}, want) || got.OwnStylesOnly {
			t.Errorf("%s: own styles only %v, policy %s", name, got.OwnStylesOnly, got.CSP)
		}
	}
}

func TestDocumentsWithoutInlineStylesKeepTheirPolicy(t *testing.T) {
	t.Parallel()
	fsys := fstest.MapFS{
		"a.html": {Data: []byte("<script>a()</script>")},
		"b.html": {Data: []byte("<p>x</p>")},
	}
	docs, err := csp.Documents(fsys, csp.Options{}, all)
	if err != nil {
		t.Fatalf("Documents: %v", err)
	}
	for name, want := range map[string]csp.Hashes{"a.html": {Scripts: []string{hash("a()")}}, "b.html": {}} {
		if got := docs[name].CSP; got != csp.Policy(csp.Options{}, want) {
			t.Errorf("%s: policy %s", name, got)
		}
	}
}

func TestDocumentsKeepTheirOwnStylesAboveTheLimit(t *testing.T) {
	t.Parallel()
	// One source costs its own length and a space.
	fits := (csp.MaxPolicy - len(csp.Policy(csp.Options{}, csp.Hashes{}))) / len(" "+hash(""))
	for _, styles := range []int{fits, fits + 1} {
		fsys := fstest.MapFS{"plain.html": {Data: []byte("<p>x</p>")}}
		for i := range styles {
			fsys[fmt.Sprintf("page%04d.html", i)] = &fstest.MapFile{Data: fmt.Appendf(nil, "<style>p%d{}</style>", i)}
		}
		docs, err := csp.Documents(fsys, csp.Options{}, all)
		if err != nil {
			t.Fatalf("Documents: %v", err)
		}
		above := styles > fits
		for name, doc := range docs {
			var want []string
			switch {
			case !above:
				for i := range styles {
					want = append(want, hash(fmt.Sprintf("p%d{}", i)))
				}
			case name != "plain.html":
				var i int
				if _, err := fmt.Sscanf(name, "page%d.html", &i); err != nil {
					t.Fatal(err)
				}
				want = []string{hash(fmt.Sprintf("p%d{}", i))}
			}
			if doc.CSP != csp.Policy(csp.Options{}, csp.Hashes{Styles: want}) || doc.OwnStylesOnly != above {
				t.Fatalf("%d styles, %s: own styles only %v, policy %s", styles, name, doc.OwnStylesOnly, doc.CSP)
			}
			if len(doc.CSP) > csp.MaxPolicy {
				t.Fatalf("%d styles, %s: the policy has %d bytes", styles, name, len(doc.CSP))
			}
		}
	}
}

// A browser ignores the slash of <script/> and runs the code that follows, so the tokenizer and the
// browser would disagree about what to hash.
func TestHashInlineRefusesASelfClosingScriptOrStyle(t *testing.T) {
	t.Parallel()
	for _, doc := range []string{"<script/>alert(1)", "<sCript/>0", "<style/>p{}", "<script src=x />", "<p>a</p><SCRIPT />b"} {
		if _, err := csp.HashInline(strings.NewReader(doc), false); err == nil {
			t.Errorf("HashInline accepted %q", doc)
		}
	}
	// Other self-closing tags stay fine.
	if _, err := csp.HashInline(strings.NewReader("<br/><img src=x />"), false); err != nil {
		t.Errorf("a self-closing void tag: %v", err)
	}
}

func TestHashInlineRefusesANullByte(t *testing.T) {
	t.Parallel()
	for _, doc := range []string{"<script>a\x00b</script>", "<style>p{\x00}</style>"} {
		if _, err := csp.HashInline(strings.NewReader(doc), false); err == nil {
			t.Errorf("HashInline accepted %q", doc)
		}
	}
}
