// SPDX-License-Identifier: Apache-2.0

package serve_test

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"golang.org/x/net/html"

	"github.com/ostendorf-cloud/static-server/internal/manifest"
	"github.com/ostendorf-cloud/static-server/internal/serve"
	"github.com/ostendorf-cloud/static-server/internal/settings"
	"github.com/ostendorf-cloud/static-server/internal/token"
)

func TestSiteModeHasRealNotFounds(t *testing.T) {
	t.Parallel()
	h := build(t, siteFiles(), "", nil)
	tests := []struct {
		target string
		code   int
		body   string
	}{
		{"/", 200, "<p>home</p>"},
		{"/index.html", 200, "<p>home</p>"},
		{"/guide", 301, `href="/guide/"`},
		{"/guide/", 200, "<title>guide</title>"},
		{"/missing", 404, "<p>gone</p>"},
		{"/missing.js", 404, "<p>gone</p>"},
		{"/empty", 404, "<p>gone</p>"},
		{"/empty/readme.txt", 200, "no index here"},
	}
	for _, tt := range tests {
		r := get(t, h, tt.target)
		if r.Code != tt.code || !strings.Contains(r.body, tt.body) {
			t.Errorf("GET %s = %d %q, want %d with %q", tt.target, r.Code, r.body, tt.code, tt.body)
		}
		if tt.code == 404 && r.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("GET %s: a 404 has Cache-Control %q", tt.target, r.Header().Get("Cache-Control"))
		}
	}
}

func TestSPAModeFallsBackToTheIndexForRoutes(t *testing.T) {
	t.Parallel()
	h := build(t, siteFiles(), "mode: spa\n", nil)
	for _, target := range []string{"/", "/some/route", "/empty", "/guide/deep"} {
		if r := get(t, h, target); r.Code != 200 || !strings.Contains(r.body, "<p>home</p>") && !strings.Contains(r.body, "<title>guide</title>") {
			t.Errorf("GET %s = %d %q, want the index", target, r.Code, r.body)
		}
	}
	for _, target := range []string{"/missing.js", "/assets/gone.css"} {
		r := get(t, h, target)
		if r.Code != 404 || strings.Contains(r.body, "<p>home</p>") || strings.Contains(r.body, "<p>gone</p>") {
			t.Errorf("GET %s = %d %q, want a plain 404", target, r.Code, r.body)
		}
	}
}

func TestCacheRules(t *testing.T) {
	t.Parallel()
	manifest := "cache:\n  immutable: [assets/]\n  revalidate: [assets/builds/]\n"
	h := build(t, siteFiles(), manifest, nil)
	for target, want := range map[string]string{
		"/assets/app.abc123.js": "public, max-age=31536000, immutable",
		"/assets/builds/m.json": "no-cache",
		"/":                     "no-cache",
		"/robots.txt":           "no-cache",
	} {
		if got := get(t, h, target).Header().Get("Cache-Control"); got != want {
			t.Errorf("GET %s: Cache-Control = %q, want %q", target, got, want)
		}
	}
	// Without a rule nothing is immutable.
	if got := get(t, build(t, siteFiles(), "", nil), "/assets/app.abc123.js").Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("Cache-Control without a rule = %q", got)
	}
}

func TestValidatorsAnswerNotModified(t *testing.T) {
	t.Parallel()
	h := build(t, siteFiles(), "", nil)
	for _, target := range []string{"/", "/assets/app.abc123.js"} {
		first := get(t, h, target)
		etag := first.Header().Get("ETag")
		if etag == "" {
			t.Fatalf("GET %s has no ETag", target)
		}
		if r := do(t, h, http.MethodGet, target, map[string]string{"If-None-Match": etag}); r.Code != http.StatusNotModified {
			t.Errorf("GET %s with its ETag = %d, want 304", target, r.Code)
		}
	}
	if get(t, h, "/").Header().Get("Last-Modified") != "" {
		t.Error("a document has Last-Modified: its validator is the hash of its content")
	}
}

func TestContentTypes(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{
		"index.html": {Data: []byte("<p>x</p>")}, "a.js": {Data: []byte("1")}, "a.wasm": {Data: []byte("\x00asm")},
		"a.woff2": {Data: []byte("x")}, "a.bin": {Data: []byte("x")}, "a.md": {Data: []byte("# x")},
		"a.vcf": {Data: []byte("BEGIN:VCARD\nEND:VCARD\n")},
	}
	h := build(t, files, "", nil)
	for target, want := range map[string]string{
		"/": "text/html; charset=utf-8", "/a.js": "text/javascript; charset=utf-8", "/a.wasm": "application/wasm",
		"/a.woff2": "font/woff2", "/a.bin": "application/octet-stream", "/a.md": "text/markdown; charset=utf-8",
		"/a.vcf": "text/vcard; charset=utf-8",
	} {
		if got := get(t, h, target).Header().Get("Content-Type"); got != want {
			t.Errorf("GET %s: Content-Type = %q, want %q", target, got, want)
		}
	}
	if got := do(t, h, http.MethodHead, "/a.vcf", nil).Header().Get("Content-Type"); got != "text/vcard; charset=utf-8" {
		t.Errorf("HEAD /a.vcf: Content-Type = %q", got)
	}
}

func TestPrecompressedCompanionsAreServed(t *testing.T) {
	t.Parallel()
	br, gz := pack(t, "br", "plain"), pack(t, "gzip", "plain")
	files := fstest.MapFS{
		"index.html": {Data: []byte("<p>x</p>")}, "app.js": {Data: []byte("plain")}, "app.js.br": {Data: br},
		"app.js.gz": {Data: gz}, "app.css": {Data: []byte("css")},
	}
	h := build(t, files, "", nil)
	for _, tt := range []struct{ accept, wantEncoding, wantBody string }{
		{"br, gzip", "br", string(br)}, {"gzip", "gzip", string(gz)}, {"gzip;q=0, br;q=0", "", "plain"}, {"", "", "plain"}, {"identity", "", "plain"},
	} {
		r := do(t, h, http.MethodGet, "/app.js", map[string]string{"Accept-Encoding": tt.accept})
		if r.Header().Get("Content-Encoding") != tt.wantEncoding || r.body != tt.wantBody {
			t.Errorf("Accept-Encoding %q = %q %q, want %q %q", tt.accept, r.Header().Get("Content-Encoding"), r.body, tt.wantEncoding, tt.wantBody)
		}
		if r.Header().Get("Vary") != "Accept-Encoding" {
			t.Errorf("Vary = %q", r.Header().Get("Vary"))
		}
	}
	// A file without a companion is served plain, and the server never compresses it on the fly.
	if r := do(t, h, http.MethodGet, "/app.css", map[string]string{"Accept-Encoding": "gzip, br"}); r.Header().Get("Content-Encoding") != "" || r.body != "css" {
		t.Errorf("app.css = %q %q", r.Header().Get("Content-Encoding"), r.body)
	}
}

func TestPrecompressedCopiesGetTheirOwnETag(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{"index.html": {Data: []byte("<p>x</p>")}, "app.js": {Data: []byte("plain")}, "app.js.gz": {Data: pack(t, "gzip", "plain")}}
	h := build(t, files, "", nil)
	plain := get(t, h, "/app.js").Header().Get("ETag")
	gz := do(t, h, http.MethodGet, "/app.js", map[string]string{"Accept-Encoding": "gzip"}).Header().Get("ETag")
	if plain == "" || gz == "" || plain == gz {
		t.Errorf("ETags: plain %q, gzip %q", plain, gz)
	}
}

func TestSubstitutedFilesAreCompressedAtStartAndStaleCopiesAreNotServed(t *testing.T) {
	t.Parallel()
	page := strings.Repeat("<a href=\""+token.Value("origin")+"/x\">x</a>\n", 60)
	files := fstest.MapFS{
		"index.html":      {Data: []byte("<p>x</p>")},
		"app.js":          {Data: []byte(strings.Repeat("var u='"+token.Value("origin")+"';\n", 60))},
		"app.js.gz":       {Data: []byte("STALE-GZIP-WITH-" + token.Value("origin"))},
		"app.js.br":       {Data: []byte("STALE-BROTLI")},
		"page.html":       {Data: []byte(page)},
		"untouched.js":    {Data: []byte("1")},
		"untouched.js.gz": {Data: pack(t, "gzip", "1")},
	}
	h := build(t, files, "", map[string]string{"PUBLIC_URL": "https://example.com"})

	r := do(t, h, http.MethodGet, "/app.js", map[string]string{"Accept-Encoding": "br, gzip"})
	if r.Header().Get("Content-Encoding") != "gzip" || strings.Contains(r.body, "STALE") {
		t.Fatalf("app.js: encoding %q, body %q", r.Header().Get("Content-Encoding"), r.body[:min(len(r.body), 40)])
	}
	zr, err := gzip.NewReader(bytes.NewReader([]byte(r.body)))
	if err != nil {
		t.Fatalf("gzip: %v", err)
	}
	plain, _ := io.ReadAll(zr)
	if !strings.Contains(string(plain), "var u='https://example.com';") || strings.Contains(string(plain), "__ss_") {
		t.Errorf("the compressed body is not substituted: %.60q", plain)
	}
	if got := r.Header().Get("Cache-Control"); got != "no-cache" {
		t.Errorf("a substituted file has Cache-Control %q", got)
	}
	// Without gzip the substituted file is served plain.
	if r := get(t, h, "/app.js"); r.Header().Get("Content-Encoding") != "" || !strings.Contains(r.body, "https://example.com") {
		t.Errorf("plain app.js = %q %.60q", r.Header().Get("Content-Encoding"), r.body)
	}
	for _, target := range []string{"/app.js.gz", "/app.js.br"} {
		if r := get(t, h, target); r.Code != http.StatusNotFound || strings.Contains(r.body, "STALE") {
			t.Errorf("GET %s = %d %q: a stale copy is served", target, r.Code, r.body)
		}
	}
	if r := do(t, h, http.MethodGet, "/untouched.js", map[string]string{"Accept-Encoding": "gzip"}); r.body != string(pack(t, "gzip", "1")) {
		t.Errorf("a copy of an unchanged file = %q", r.body)
	}
	html := do(t, h, http.MethodGet, "/page.html", map[string]string{"Accept-Encoding": "gzip"})
	if html.Header().Get("Content-Encoding") != "gzip" || html.Header().Get("Last-Modified") != "" {
		t.Errorf("page.html: encoding %q, Last-Modified %q", html.Header().Get("Content-Encoding"), html.Header().Get("Last-Modified"))
	}
}

func TestBasePath(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{
		"index.html": {Data: []byte(`<link href="` + token.Base + `/a.css"><a href="` + token.Base + `/">home</a>`)},
		"a.css":      {Data: []byte("p{}")},
	}
	h := build(t, files, "", map[string]string{"PUBLIC_URL": "https://example.com/app"})
	if r := get(t, h, "/app/"); r.Code != 200 || !strings.Contains(r.body, `href="/app/a.css"`) {
		t.Errorf("GET /app/ = %d %q", r.Code, r.body)
	}
	if r := get(t, h, "/app/a.css"); r.Code != 200 {
		t.Errorf("GET /app/a.css = %d", r.Code)
	}
	if r := get(t, h, "/app"); r.Code != http.StatusMovedPermanently || r.Header().Get("Location") != "/app/" {
		t.Errorf("GET /app = %d, Location %q", r.Code, r.Header().Get("Location"))
	}
	if r := get(t, h, "/app?x=1"); r.Header().Get("Location") != "/app/?x=1" {
		t.Errorf("GET /app?x=1 Location = %q", r.Header().Get("Location"))
	}
	for _, target := range []string{"/", "/a.css", "/other/a.css", "/application/a.css"} {
		if r := get(t, h, target); r.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404 outside the base path", target, r.Code)
		}
	}
}

func TestPlaceholdersInTheAnswersOfAnImage(t *testing.T) {
	t.Parallel()
	manifest := `
variables:
  docs_url: {type: url}
  imprint_url: {type: url}
origin_with_base: [llms.txt]
`
	files := fstest.MapFS{
		"index.html": {Data: []byte(`<a href="` + token.Value("docs_url") + `">d</a><a href="` + token.Value("imprint_url") + `">i</a><p>` + token.Value("origin") + token.Base + `</p>`)},
		"llms.txt":   {Data: []byte(token.Value("origin") + "/x\n")},
	}
	h := build(t, files, manifest, map[string]string{"PUBLIC_URL": "https://example.com/app", "VAR_DOCS_URL": "https://docs.example.com"})
	r := get(t, h, "/app/")
	if !strings.Contains(r.body, `<a href="https://docs.example.com">d</a>`) || strings.Contains(r.body, ">i<") || !strings.Contains(r.body, "https://example.com/app") {
		t.Errorf("index = %q", r.body)
	}
	if r := get(t, h, "/app/llms.txt"); r.body != "https://example.com/app/x\n" {
		t.Errorf("llms.txt = %q", r.body)
	}
}

func TestRuntimeConfig(t *testing.T) {
	t.Parallel()
	manifest := `
mode: spa
variables:
  api_url: {type: url, required: true}
  docs_url: {type: url}
runtime_config: {path: /config.json, variables: [api_url, docs_url]}
`
	files := fstest.MapFS{"index.html": {Data: []byte("<p>x</p>")}, "config.json": {Data: []byte(`{"api_url":"https://build.example.com"}`)}}
	h := build(t, files, manifest, map[string]string{"VAR_API_URL": "https://api.example.com"})
	for _, target := range []string{"/config.json", "//config.json", "/./config.json", "/config.json/", "/x/../config.json"} {
		r := get(t, h, target)
		if r.body != "{\"api_url\":\"https://api.example.com\"}\n" || r.Header().Get("Cache-Control") != "no-cache" || r.Header().Get("ETag") == "" {
			t.Errorf("GET %s = %q, Cache-Control %q", target, r.body, r.Header().Get("Cache-Control"))
		}
	}
}

func TestATextOfEveryLanguageReachesThePageUnchanged(t *testing.T) {
	t.Parallel()
	const manifest = `
variables:
  city: {type: text}
runtime_config: {path: /config.json, variables: [city]}
`
	placeholder := token.Value("city")
	files := fstest.MapFS{
		"index.html": {Data: []byte(`<!doctype html><title>x</title><p title="` + placeholder + `">` + placeholder + `</p><script>var city="` + placeholder + `"</script>`)},
		"data.json":  {Data: []byte(`{"city":"` + placeholder + `"}`)},
	}
	for _, want := range []string{"Müller", "Musterstraße 1", "Köln", "Łódź", "Γιώργος Παπαδόπουλος"} {
		t.Run(want, func(t *testing.T) {
			t.Parallel()
			h := build(t, files, manifest, map[string]string{"VAR_CITY": want})
			r := get(t, h, "/")
			if got := r.Header().Get("Content-Type"); r.Code != http.StatusOK || got != "text/html; charset=utf-8" {
				t.Fatalf("GET / = %d with Content-Type %q", r.Code, got)
			}
			title, text, script := paragraphAndScript(t, r.body)
			if title != want || text != want || script != `var city="`+want+`"` {
				t.Errorf("attribute %q, text %q, script %q; want %q in each", title, text, script, want)
			}
			sum := sha256.Sum256([]byte(script))
			hash := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
			if policy := r.Header().Get("Content-Security-Policy"); !strings.Contains(policy, hash) {
				t.Errorf("the policy %q has no hash %s of the script", policy, hash)
			}
			for _, target := range []string{"/config.json", "/data.json"} {
				r := get(t, h, target)
				var got struct {
					City string `json:"city"`
				}
				if err := json.Unmarshal([]byte(r.body), &got); r.Code != http.StatusOK || err != nil || got.City != want {
					t.Errorf("GET %s = %d %q, %v; want the city %q", target, r.Code, r.body, err, want)
				}
			}
		})
	}
}

// paragraphAndScript returns the title and the text of the one paragraph of a document and the
// content of its one script, as the HTML parser reads them.
func paragraphAndScript(t *testing.T, doc string) (title, text, script string) {
	t.Helper()
	root, err := html.Parse(strings.NewReader(doc))
	if err != nil {
		t.Fatalf("parse the page: %v", err)
	}
	for n := range root.Descendants() {
		if n.Type != html.ElementNode || n.FirstChild == nil {
			continue
		}
		switch n.Data {
		case "p":
			text = n.FirstChild.Data
			for _, a := range n.Attr {
				if a.Key == "title" {
					title = a.Val
				}
			}
		case "script":
			script = n.FirstChild.Data
		}
	}
	return title, text, script
}

func TestNewAppRefusesWhatIsNotASite(t *testing.T) {
	t.Parallel()
	s, err := settings.Load(manifest.Manifest{Mode: "site", Limits: manifest.DefaultLimits()}, nil, settings.Options{})
	if err != nil {
		t.Fatal(err)
	}
	for name, files := range map[string]fstest.MapFS{
		"no index":              {"a.html": {Data: []byte("x")}},
		"a placeholder is left": {"index.html": {Data: []byte(`<a href="` + token.Value("undeclared") + `">`)}},
		"an index directory":    {"index.html/x": {Data: []byte("x")}},
	} {
		if _, err := serve.NewApp(files, s); err == nil {
			t.Errorf("%s: NewApp accepted the site", name)
		}
	}
}

func TestAMissUnderAnImmutablePrefixIsA404InEveryMode(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"site", "spa"} {
		h := build(t, siteFiles(), "mode: "+mode+"\ncache:\n  immutable: [assets/]\n", nil)
		for _, target := range []string{"/assets/missing", "/assets/missing/deeper", "/assets/builds", "/assets"} {
			r := get(t, h, target)
			if r.Code == http.StatusOK && strings.Contains(r.body, "<p>home</p>") {
				t.Errorf("%s: GET %s answered the index", mode, target)
			}
		}
	}
	// Elsewhere the app still has its routes.
	h := build(t, siteFiles(), "mode: spa\ncache:\n  immutable: [assets/]\n", nil)
	if r := get(t, h, "/some/route"); !strings.Contains(r.body, "<p>home</p>") {
		t.Errorf("a route of the app lost its fallback: %d", r.Code)
	}
}

func TestGzipCompanionNegotiation(t *testing.T) {
	t.Parallel()
	packed := pack(t, "gzip", "plain")
	h := build(t, fstest.MapFS{
		"index.html": {Data: []byte("<p>x</p>")},
		"app.js":     {Data: []byte("plain")},
		"app.js.gz":  {Data: packed},
	}, "", nil)
	checkWildcard(t, h, "/app.js", string(packed))
	request := func(fields ...string) response {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/app.js", nil)
		for _, field := range fields {
			req.Header.Add("Accept-Encoding", field)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return response{ResponseRecorder: rec, body: rec.Body.String()}
	}
	checkGzip(t, request("br, gzip"), string(packed), "br, gzip")
	checkGzip(t, request("br", "gzip"), string(packed), "br then gzip")
	if r := request("*", "gzip;q=0"); r.Header().Get("Content-Encoding") != "" || r.body != "plain" {
		t.Error("gzip exclusion on the second line did not override the wildcard")
	}
}
