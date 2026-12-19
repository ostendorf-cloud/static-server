// SPDX-License-Identifier: Apache-2.0

package serve_test

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ostendorf-cloud/static-server/internal/manifest"
	"github.com/ostendorf-cloud/static-server/internal/serve"
	"github.com/ostendorf-cloud/static-server/internal/settings"
	"github.com/ostendorf-cloud/static-server/internal/token"
)

// TestADirectoryWithoutItsSlashRedirects asks for a directory that has an index without the
// slash at the end. A page served there would resolve its relative links one level too high.
func TestADirectoryWithoutItsSlashRedirects(t *testing.T) {
	t.Parallel()
	files := siteFiles()
	files["guide/deep/index.html"] = &fstest.MapFile{Data: []byte("<!doctype html><title>deep</title>")}
	files["a b/index.html"] = &fstest.MapFile{Data: []byte("<!doctype html><title>space</title>")}
	files["%2f%2fexample.org/index.html"] = &fstest.MapFile{Data: []byte("<!doctype html><title>escaped</title>")}
	files["q?x#y/index.html"] = &fstest.MapFile{Data: []byte("<!doctype html><title>marks</title>")}
	for _, mode := range []string{"site", "spa"} {
		for base, public := range map[string]string{"": "https://example.com", "/app": "https://example.com/app"} {
			h := build(t, files, "mode: "+mode+"\n", map[string]string{"PUBLIC_URL": public})
			for target, want := range map[string]string{
				"/guide":                  "/guide/",
				"/guide?a=1&b=%2F":        "/guide/?a=1&b=%2F",
				"/guide/deep":             "/guide/deep/",
				"/guide/.":                "/guide/",
				"/guide/deep/..":          "/guide/",
				"/empty/../guide":         "/guide/",
				"//guide":                 "/guide/",
				"/a%20b":                  "/a%20b/",
				"/%252f%252fexample.org":  "/%252f%252fexample.org/",
				"/q%3Fx%23y":              "/q%3Fx%23y/",
				"/guide/deep/../../guide": "/guide/",
			} {
				r := get(t, h, base+target)
				if got := r.Header().Get("Location"); r.Code != http.StatusMovedPermanently || got != base+want {
					t.Errorf("%s, base %q: GET %s = %d to %q, want 301 to %q", mode, base, target, r.Code, got, base+want)
				}
				if r.Header().Get("Content-Security-Policy") == "" || r.Header().Get("X-Content-Type-Options") != "nosniff" {
					t.Errorf("%s: the redirect of %s lacks the security headers", mode, target)
				}
			}
			if r := do(t, h, http.MethodHead, base+"/guide", nil); r.Code != http.StatusMovedPermanently || r.Header().Get("Location") != base+"/guide/" {
				t.Errorf("%s: HEAD /guide = %d to %q", mode, r.Code, r.Header().Get("Location"))
			}
			// With the slash, and for everything that is no directory with an index, nothing redirects.
			for _, target := range []string{"/", "/guide/", "/guide/deep/", "/guide/index.html", "/empty", "/missing", "/robots.txt", "/.git", "/.well-known", "/guide%5C"} {
				if r := get(t, h, base+target); r.Code == http.StatusMovedPermanently {
					t.Errorf("%s, base %q: GET %s redirects to %q", mode, base, target, r.Header().Get("Location"))
				}
			}
		}
	}
}

// TestARedirectEscapesAQueryThatIsNotPlain sets queries with bytes that must not reach a header
// as they are. The redirect keeps the query and writes those bytes as percent escapes.
func TestARedirectEscapesAQueryThatIsNotPlain(t *testing.T) {
	t.Parallel()
	h := build(t, siteFiles(), "", map[string]string{"PUBLIC_URL": "https://example.com/app"})
	for _, target := range []string{"/app", "/app/guide"} {
		for query, want := range map[string]string{
			"a=1&b=%0D%0A":           "?a=1&b=%0D%0A",
			"a=1\r\nSet-Cookie: x=1": "?a=1%0D%0ASet-Cookie:%20x=1",
			"a=1 b":                  "?a=1%20b",
			"a=\x00":                 "?a=%00",
			"a=\x7f":                 "?a=%7F",
			"a=é":                    "?a=%C3%A9",
			"q=München&x=\xff":       "?q=M%C3%BCnchen&x=%FF",
			"a=1#fragment":           "?a=1%23fragment",
			"a=%zz&b=100%":           "?a=%zz&b=100%",
			"":                       "",
		} {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
			req.URL.RawQuery = query
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if got := rec.Header().Get("Location"); rec.Code != http.StatusMovedPermanently || got != target+"/"+want {
				t.Errorf("GET %s with the query %q = %d to %q, want 301 to %q", target, query, rec.Code, got, target+"/"+want)
			}
		}
	}
}

// TestARedirectStaysOnTheHost builds sites whose directories have names that a browser could read
// as another host. Whatever the request says, the target is a path on this host.
func TestARedirectStaysOnTheHost(t *testing.T) {
	t.Parallel()
	files := fstest.MapFS{"index.html": {Data: []byte("<p>home</p>")}}
	for _, dir := range []string{`\example.org`, `\\example.org`, "example.org", "%5Cexample.org", "http:", "http:/example.org", " ", "\t", "..."} {
		files[dir+"/index.html"] = &fstest.MapFile{Data: []byte("<p>x</p>")}
	}
	h := build(t, files, "", nil)
	for _, target := range []string{
		"//example.org", "///example.org", "/%2Fexample.org", "/%5Cexample.org", "/%5C%5Cexample.org", "/\\example.org",
		"/%255Cexample.org", "/http:", "/http:/example.org", "/http:%2F%2Fexample.org", "/%20", "/%09", "/...", "/.%2F/example.org",
	} {
		req := get(t, h, target)
		location := req.Header().Get("Location")
		if req.Code != http.StatusMovedPermanently {
			continue
		}
		u, err := url.Parse(location)
		if err != nil || u.Host != "" || u.Scheme != "" || !strings.HasPrefix(location, "/") ||
			strings.HasPrefix(location, "//") || strings.ContainsAny(location, "\\ \t") {
			t.Errorf("GET %s redirects to %q, which may leave the host", target, location)
		}
	}
}

func TestZstandardCompanionsAreServed(t *testing.T) {
	t.Parallel()
	br, zst, gz, cssZst := pack(t, "br", "plain"), pack(t, "zstd", "plain"), pack(t, "gzip", "plain"), pack(t, "zstd", "css")
	files := fstest.MapFS{
		"index.html": {Data: []byte("<p>x</p>")},
		"app.js":     {Data: []byte("plain")}, "app.js.br": {Data: br},
		"app.js.zst": {Data: zst}, "app.js.gz": {Data: gz},
		"app.css": {Data: []byte("css")}, "app.css.zst": {Data: cssZst}, "app.css.gz": {Data: pack(t, "gzip", "css")},
		"photo.png": {Data: []byte("png")}, "photo.png.zst": {Data: []byte("PNG-ZSTD")},
		"changed.js":     {Data: []byte("var u='" + token.Value("origin") + "';")},
		"changed.js.zst": {Data: []byte("STALE-ZSTD-WITH-" + token.Value("origin"))},
	}
	h := build(t, files, "", map[string]string{"PUBLIC_URL": "https://example.com"})
	for _, tt := range []struct{ target, accept, wantEncoding, wantBody string }{
		{"/app.js", "zstd", "zstd", string(zst)},
		{"/app.js", "gzip, zstd", "zstd", string(zst)},
		{"/app.js", "zstd, br, gzip", "br", string(br)},
		{"/app.js", "ZSTD;q=0.5", "zstd", string(zst)},
		{"/app.js", "zstd;q=0, gzip", "gzip", string(gz)},
		{"/app.js", "zstd;q=0", "", "plain"},
		{"/app.js", "zstdx, xzstd", "", "plain"},
		{"/app.css", "br, zstd, gzip", "zstd", string(cssZst)},
		// A type that the server does not compress has no copy.
		{"/photo.png", "zstd", "", "png"},
	} {
		r := do(t, h, http.MethodGet, tt.target, map[string]string{"Accept-Encoding": tt.accept})
		if r.Header().Get("Content-Encoding") != tt.wantEncoding || r.body != tt.wantBody {
			t.Errorf("GET %s with %q = %q %q, want %q %q", tt.target, tt.accept, r.Header().Get("Content-Encoding"), r.body, tt.wantEncoding, tt.wantBody)
		}
		if tt.wantEncoding != "" && (r.Header().Get("Vary") != "Accept-Encoding" || !strings.Contains(r.Header().Get("ETag"), "-"+tt.wantEncoding)) {
			t.Errorf("GET %s with %q: Vary %q, ETag %q", tt.target, tt.accept, r.Header().Get("Vary"), r.Header().Get("ETag"))
		}
	}
	// The copy of a file that the settings changed still holds the placeholder of the build.
	for _, accept := range []string{"zstd", ""} {
		r := do(t, h, http.MethodGet, "/changed.js", map[string]string{"Accept-Encoding": accept})
		if r.Code != http.StatusOK || r.Header().Get("Content-Encoding") != "" || r.body != "var u='https://example.com';" {
			t.Errorf("GET /changed.js with %q = %d %q %q", accept, r.Code, r.Header().Get("Content-Encoding"), r.body)
		}
	}
	if r := get(t, h, "/changed.js.zst"); r.Code != http.StatusNotFound || strings.Contains(r.body, "STALE") {
		t.Errorf("GET /changed.js.zst = %d %q: a stale copy is served", r.Code, r.body)
	}
}

func TestHealthAnswersUnavailableOnceTheShutdownBegan(t *testing.T) {
	t.Parallel()
	m, err := manifest.Parse(strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	s, err := settings.Load(m, map[string]string{"STATIC_SERVER_PUBLIC_URL": "https://example.com/app"}, settings.Options{})
	if err != nil {
		t.Fatal(err)
	}
	app, err := serve.NewApp(siteFiles(), s)
	if err != nil {
		t.Fatal(err)
	}
	stopping := make(chan struct{})
	options := serve.OptionsOf(s)
	options.Stopping = stopping
	h := serve.Handler(app, options, slog.New(slog.DiscardHandler), nil)
	for _, target := range []string{"/healthz", "/app/healthz"} {
		if r := get(t, h, target); r.Code != http.StatusOK || r.body != `{"status":"ok"}` {
			t.Errorf("before the shutdown: GET %s = %d %q", target, r.Code, r.body)
		}
	}
	close(stopping)
	for _, target := range []string{"/healthz", "/app/healthz"} {
		r := get(t, h, target)
		if r.Code != http.StatusServiceUnavailable || r.body != `{"status":"stopping"}` || r.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("after the shutdown began: GET %s = %d %q %q", target, r.Code, r.body, r.Header().Get("Cache-Control"))
		}
		if r.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("GET %s after the shutdown began lacks the security headers", target)
		}
	}
	// Requests that are still running get their files.
	if r := get(t, h, "/app/"); r.Code != http.StatusOK {
		t.Errorf("GET /app/ after the shutdown began = %d", r.Code)
	}
}
