// SPDX-License-Identifier: Apache-2.0

package serve_test

import (
	"io/fs"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ostendorf-cloud/static-server/internal/token"
)

func noStoreFiles(t testing.TB) fstest.MapFS {
	t.Helper()
	return fstest.MapFS{
		"index.html":           {Data: []byte("<p>home</p>")},
		"vault/index.html":     {Data: []byte("<p>vault</p>")},
		"vault/page.html":      {Data: []byte("<p>page</p>")},
		"vault/app.js":         {Data: []byte("plain")},
		"vault/app.js.br":      {Data: pack(t, "br", "plain")},
		"vaults.html":          {Data: []byte("<p>vaults</p>")},
		"assets/secret/a.js":   {Data: []byte("a")},
		"assets/app.abc123.js": {Data: []byte("b")},
	}
}

func TestNoStore(t *testing.T) {
	t.Parallel()
	h := build(t, noStoreFiles(t), "cache:\n  immutable: [assets/]\n  no_store: [assets/secret/, vault/]\n", nil)
	for target, want := range map[string]string{
		"/vault/":               "no-store",
		"/vault/page.html":      "no-store",
		"/assets/secret/a.js":   "no-store",
		"/":                     "no-cache",
		"/vaults.html":          "no-cache",
		"/assets/app.abc123.js": "public, max-age=31536000, immutable",
	} {
		if got := get(t, h, target).Header().Get("Cache-Control"); got != want {
			t.Errorf("GET %s: Cache-Control = %q, want %q", target, got, want)
		}
	}
	if r := get(t, h, "/vault"); r.Code != http.StatusMovedPermanently {
		t.Errorf("GET /vault = %d, want 301", r.Code)
	}
}

func TestNoStoreAnswersKeepItWhenValidated(t *testing.T) {
	t.Parallel()
	h := build(t, noStoreFiles(t), "cache:\n  no_store: [vault/]\n", nil)
	etag := get(t, h, "/vault/page.html").Header().Get("ETag")
	if etag == "" {
		t.Fatal("no ETag")
	}
	r := do(t, h, http.MethodGet, "/vault/page.html", map[string]string{"If-None-Match": etag})
	if r.Code != http.StatusNotModified || r.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("conditional GET = %d, Cache-Control %q", r.Code, r.Header().Get("Cache-Control"))
	}
}

func TestNoStoreCoversPrecompressedCompanions(t *testing.T) {
	t.Parallel()
	h := build(t, noStoreFiles(t), "cache:\n  no_store: [vault/]\n", nil)
	r := do(t, h, http.MethodGet, "/vault/app.js", map[string]string{"Accept-Encoding": "br"})
	if r.Header().Get("Content-Encoding") != "br" || r.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("br answer: encoding %q, Cache-Control %q", r.Header().Get("Content-Encoding"), r.Header().Get("Cache-Control"))
	}
}

func TestNoStoreWinsOverAFileTheServerChanged(t *testing.T) {
	t.Parallel()
	files := noStoreFiles(t)
	files["vault/app.js"] = &fstest.MapFile{Data: []byte("var u='" + token.Value("origin") + "';" + strings.Repeat(" x", 1000))}
	h := build(t, files, "cache:\n  no_store: [vault/]\n", map[string]string{"PUBLIC_URL": "https://example.com"})
	for _, accept := range []string{"", "gzip"} {
		r := do(t, h, http.MethodGet, "/vault/app.js", map[string]string{"Accept-Encoding": accept})
		if r.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("Accept-Encoding %q: Cache-Control = %q", accept, r.Header().Get("Cache-Control"))
		}
	}
}

func TestNoStoreOfASpaRoute(t *testing.T) {
	t.Parallel()
	h := build(t, noStoreFiles(t), "mode: spa\ncache:\n  no_store: [s/]\n", nil)
	r := get(t, h, "/s/abc")
	if r.Code != http.StatusOK || !strings.Contains(r.body, "<p>home</p>") || r.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("GET /s/abc = %d, %q, Cache-Control %q", r.Code, r.body, r.Header().Get("Cache-Control"))
	}
	for _, target := range []string{"/other", "/"} {
		if got := get(t, h, target).Header().Get("Cache-Control"); got != "no-cache" {
			t.Errorf("GET %s: Cache-Control = %q, want no-cache", target, got)
		}
	}
}

func TestNoStoreOfTheRuntimeConfig(t *testing.T) {
	t.Parallel()
	for path, want := range map[string]string{"/vault/config.json": "no-store", "/config.json": "no-cache"} {
		manifest := "variables:\n  api_url: {type: url}\nruntime_config: {path: " + path + ", variables: [api_url]}\ncache:\n  no_store: [vault/]\n"
		files := fstest.MapFS{"index.html": {Data: []byte("<p>x</p>")}}
		h := build(t, files, manifest, map[string]string{"VAR_API_URL": "https://api.example.com"})
		if got := get(t, h, path).Header().Get("Cache-Control"); got != want {
			t.Errorf("GET %s: Cache-Control = %q, want %q", path, got, want)
		}
	}
}

func TestNoStoreOfTheRedirectOfADirectory(t *testing.T) {
	t.Parallel()
	files := noStoreFiles(t)
	files["docs/index.html"] = &fstest.MapFile{Data: []byte("<p>docs</p>")}
	h := build(t, files, "cache:\n  no_store: [vault/]\n", nil)
	for target, want := range map[string]struct{ location, cache string }{
		"/vault?token=x": {"/vault/?token=x", "no-store"},
		"/docs?token=x":  {"/docs/?token=x", ""},
	} {
		r := get(t, h, target)
		if r.Code != http.StatusMovedPermanently || r.Header().Get("Location") != want.location || r.Header().Get("Cache-Control") != want.cache {
			t.Errorf("GET %s = %d to %q, Cache-Control %q, want 301 to %q with %q",
				target, r.Code, r.Header().Get("Location"), r.Header().Get("Cache-Control"), want.location, want.cache)
		}
	}
}

// The redirect from the base path carries the query too.
func TestNoStoreOfTheRedirectOfTheBasePath(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{
		"index.html":       {Data: []byte("vault/index.html"), Mode: fs.ModeSymlink},
		"vault/index.html": {Data: []byte("<p>vault</p>")},
	}
	h := build(t, files, "cache:\n  no_store: [vault/]\n", map[string]string{"PUBLIC_URL": "https://example.com/app"})
	r := get(t, h, "/app?token=x")
	if r.Code != http.StatusMovedPermanently || r.Header().Get("Location") != "/app/?token=x" || r.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("GET /app = %d to %q, Cache-Control %q", r.Code, r.Header().Get("Location"), r.Header().Get("Cache-Control"))
	}
}
