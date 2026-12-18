// SPDX-License-Identifier: Apache-2.0

package serve_test

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ostendorf-cloud/static-server/internal/manifest"
	"github.com/ostendorf-cloud/static-server/internal/serve"
	"github.com/ostendorf-cloud/static-server/internal/settings"
)

// build returns the handler for a site made of files and a manifest, with the settings of env.
func build(t testing.TB, files fstest.MapFS, manifestText string, env map[string]string) http.Handler {
	t.Helper()
	m, err := manifest.Parse(strings.NewReader(manifestText))
	if err != nil {
		t.Fatalf("manifest: %v", err)
	}
	full := map[string]string{}
	for k, v := range env {
		full[settings.Prefix+k] = v
	}
	s, err := settings.Load(m, full, settings.Options{})
	if err != nil {
		t.Fatalf("settings: %v", err)
	}
	app, err := serve.NewApp(files, s)
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	logger := slog.New(slog.DiscardHandler)
	return serve.Handler(app, serve.OptionsOf(s), logger, nil)
}

type response struct {
	*httptest.ResponseRecorder
	body string
}

func do(t testing.TB, h http.Handler, method, target string, headers map[string]string) response {
	t.Helper()
	req := httptest.NewRequestWithContext(t.Context(), method, target, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return response{ResponseRecorder: rec, body: rec.Body.String()}
}

func get(t testing.TB, h http.Handler, target string) response {
	t.Helper()
	return do(t, h, http.MethodGet, target, nil)
}

// siteFiles is a small prerendered site with something to hide.
func siteFiles() fstest.MapFS {
	return fstest.MapFS{
		"index.html":           {Data: []byte("<!doctype html><title>home</title><script>boot()</script><p>home</p>")},
		"404.html":             {Data: []byte("<!doctype html><title>gone</title><p>gone</p>")},
		"guide/index.html":     {Data: []byte("<!doctype html><title>guide</title>")},
		"empty/readme.txt":     {Data: []byte("no index here")},
		"assets/app.abc123.js": {Data: []byte("console.log(1)")},
		"assets/builds/m.json": {Data: []byte(`{"id":1}`)},
		"robots.txt":           {Data: []byte("User-agent: *\n")},
		".env":                 {Data: []byte("SECRET-IN-DOTFILE")},
		".git/config":          {Data: []byte("SECRET-IN-DOTDIR")},
		"guide/.hidden":        {Data: []byte("SECRET-IN-NESTED-DOTFILE")},
		".well-known/security.txt": {
			Data: []byte("Contact: mailto:security@example.com\n"),
		},
		".well-known/other.txt": {Data: []byte("SECRET-NOT-LISTED")},
	}
}
