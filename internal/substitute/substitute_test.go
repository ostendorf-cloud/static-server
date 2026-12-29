// SPDX-License-Identifier: Apache-2.0

package substitute_test

import (
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ostendorf-cloud/static-server/internal/substitute"
	"github.com/ostendorf-cloud/static-server/internal/token"
)

func opts(base string, values map[string]string) substitute.Options {
	if values == nil {
		values = map[string]string{}
	}
	if _, ok := values["origin"]; !ok {
		values["origin"] = "https://example.com"
	}
	return substitute.Options{Values: values, BasePath: base, OriginWithBase: map[string]bool{"llms.txt": true}}
}

func content(t *testing.T, name, in string, o substitute.Options) string {
	t.Helper()
	got, err := substitute.Content(name, []byte(in), o)
	if err != nil {
		t.Fatalf("Content(%s): %v", name, err)
	}
	return string(got)
}

func TestBasePath(t *testing.T) {
	t.Parallel()
	in := `<link href="` + token.Base + `/a.css"><a href="` + token.Base + `/">home</a><a href="` + token.Base + `">bare</a>`
	tests := []struct{ name, base, want string }{
		{"below a path", "/app", `<link href="/app/a.css"><a href="/app/">home</a><a href="/app">bare</a>`},
		{"at the root", "", `<link href="/a.css"><a href="/">home</a><a href="/">bare</a>`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := content(t, "index.html", in, opts(tt.base, nil)); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestOriginAndValues(t *testing.T) {
	t.Parallel()
	const links = "https://__ss_origin__.invalid/__ss_base__/guide/\nhttps://__ss_origin__.invalid/guide/"
	for _, base := range []string{"", "/app"} {
		url := "https://example.com" + base + "/guide/"
		for _, slash := range []string{"/", `\/`, `\u002F`} {
			in := strings.ReplaceAll(links, "/", slash)
			want := strings.ReplaceAll(url+"\n"+url, "/", slash)
			if got := content(t, "llms.txt", in, opts(base, nil)); got != want {
				t.Errorf("listed links = %q, want %q", got, want)
			}
		}
	}
	o := opts("/app", map[string]string{"docs_url": "https://docs.example.com"})
	tests := []struct{ name, file, in, want string }{
		{"origin", "index.html", token.Value("origin") + "/x", "https://example.com/x"},
		{"origin and base", "index.html", token.Value("origin") + token.Base + "/x", "https://example.com/app/x"},
		{"origin and doubled base", "index.html", token.Value("origin") + token.Base + token.Base + "/x", "https://example.com/app/x"},
		{"origin of a listed file takes the base", "llms.txt", token.Value("origin") + "/x", "https://example.com/app/x"},
		{"origin of a listed file in a folder does not", "sub/llms.txt", token.Value("origin") + "/x", "https://example.com/x"},
		{"variable", "index.html", token.Value("docs_url") + "/guide", "https://docs.example.com/guide"},
		{"escaped slash of JSON", "a.json", strings.ReplaceAll(token.Value("docs_url"), "/", `\/`), `https:\/\/docs.example.com`},
		{"escaped slash of a payload", "a.js", `"` + strings.ReplaceAll(token.Base, "/", `/`) + `"`, `"/app"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := content(t, tt.file, tt.in, o); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestEmptyVariableRemovesElementsAndLines(t *testing.T) {
	t.Parallel()
	o := opts("", map[string]string{"imprint_url": "", "privacy_url": "", "docs_url": "https://docs.example.com"})
	html := `<footer><a href="` + token.Value("imprint_url") + `">Imprint <b>x</b></a><br><img src="` + token.Value("privacy_url") + `"><a href="` + token.Value("docs_url") + `">Docs</a>` +
		`<nav data-ss-any="` + token.Value("imprint_url") + ` ` + token.Value("privacy_url") + `"><a>legal</a></nav>` +
		`<nav data-ss-any="` + token.Value("imprint_url") + ` ` + token.Value("docs_url") + `"><a>both</a></nav></footer>`
	got := content(t, "index.html", html, o)
	if strings.Contains(got, "Imprint") || strings.Contains(got, "<img") || strings.Contains(got, "legal") {
		t.Errorf("an element of an empty variable stays: %s", got)
	}
	if !strings.Contains(got, `<a href="https://docs.example.com">Docs</a>`) || !strings.Contains(got, "both") {
		t.Errorf("an element that should stay is gone: %s", got)
	}
	text := "User-agent: *\nSitemap: " + token.Value("imprint_url") + "\nSitemap: " + token.Value("docs_url") + "/s.xml\n"
	if got := content(t, "robots.txt", text, o); got != "User-agent: *\nSitemap: https://docs.example.com/s.xml\n" {
		t.Errorf("robots.txt = %q", got)
	}
	// Anywhere else an empty variable is an empty string.
	if got := content(t, "a.js", `x="`+token.Value("imprint_url")+`"`, o); got != `x=""` {
		t.Errorf("a.js = %q", got)
	}
}

func TestApplyFailsOnALeftoverPlaceholder(t *testing.T) {
	t.Parallel()
	for _, in := range []string{
		`<a href="` + token.Value("unknown") + `">`,
		`<a href="/` + token.Marker + `x__/page">`,
		"%5F%5Fss_x%5F%5F",
	} {
		fsys := fstest.MapFS{"index.html": {Data: []byte(in)}}
		if _, err := substitute.Apply(fsys, opts("", nil)); err == nil || !strings.Contains(err.Error(), "left") {
			t.Errorf("Apply(%q) error = %v, want a placeholder left", in, err)
		}
	}
}

func TestApplyLeavesOtherFilesAndCompresses(t *testing.T) {
	t.Parallel()
	big := strings.Repeat(token.Value("origin")+"/page\n", 100)
	fsys := fstest.MapFS{
		"index.html": {Data: []byte("<p>plain</p>")},
		"a.js":       {Data: []byte(big)},
		"image.png":  {Data: []byte("\x89PNG data")},
	}
	over, err := substitute.Apply(fsys, opts("", nil))
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if over.Count() != 1 {
		t.Errorf("Count = %d, want 1", over.Count())
	}
	f, ok := over.Changed("a.js")
	if !ok || !strings.Contains(string(f.Data), "https://example.com/page") || len(f.Gzip) == 0 || f.ETag == "" {
		t.Errorf("a.js was not substituted and compressed: %+v", f)
	}
	if _, ok := over.Changed("image.png"); ok {
		t.Error("a binary file was substituted")
	}
	b, err := fs.ReadFile(over, "a.js")
	if err != nil || !strings.Contains(string(b), "https://example.com/page") {
		t.Errorf("ReadFile of the overlay = %q, %v", b, err)
	}
	if b, _ := fs.ReadFile(over, "image.png"); string(b) != "\x89PNG data" {
		t.Errorf("a binary file changed: %q", b)
	}
}

func TestEscapedMarkersShowAsText(t *testing.T) {
	t.Parallel()
	in := "/__ss*_base__ and https://__ss*_origin__.invalid and __ss**_x__ and " + token.Value("origin")
	fsys := fstest.MapFS{"index.html": {Data: []byte(in)}}
	over, err := substitute.Apply(fsys, opts("/app", nil))
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	b, _ := fs.ReadFile(over, "index.html")
	want := "/__ss_base__ and https://__ss_origin__.invalid and __ss*_x__ and https://example.com"
	if string(b) != want {
		t.Errorf("got %q, want %q", b, want)
	}
}
