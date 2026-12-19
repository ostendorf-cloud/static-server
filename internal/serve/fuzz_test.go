// SPDX-License-Identifier: Apache-2.0

package serve_test

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/static-server/internal/manifest"
	"github.com/ostendorf-cloud/static-server/internal/serve"
	"github.com/ostendorf-cloud/static-server/internal/settings"
	"github.com/ostendorf-cloud/static-server/internal/token"
)

// FuzzResolvePath sends any request path to a site on a real directory that has
// a secret next to it, a hidden file and a link out of it. The server must
// never answer with a secret, never answer 200 for a hidden name, and never
// panic.
func FuzzResolvePath(f *testing.F) {
	parent := f.TempDir()
	site := filepath.Join(parent, "site")
	must := func(err error) {
		f.Helper()
		if err != nil {
			f.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(parent, "secret.txt"), []byte("SECRET-OUTSIDE"), 0o600))
	must(os.MkdirAll(filepath.Join(site, ".well-known"), 0o750))
	must(os.MkdirAll(filepath.Join(site, "sub", ".git"), 0o750))
	must(os.WriteFile(filepath.Join(site, "index.html"), []byte("<p>home</p>"), 0o600))
	must(os.WriteFile(filepath.Join(site, ".env"), []byte("SECRET-DOT"), 0o600))
	must(os.WriteFile(filepath.Join(site, "sub", ".git", "config"), []byte("SECRET-DOT"), 0o600))
	must(os.WriteFile(filepath.Join(site, ".well-known", "other.txt"), []byte("SECRET-DOT"), 0o600))
	must(os.WriteFile(filepath.Join(site, ".well-known", "security.txt"), []byte("Contact: x"), 0o600))
	must(os.WriteFile(filepath.Join(site, "sub", "page.txt"), []byte("page"), 0o600))
	// Directories with an index: a request without the slash at the end redirects.
	must(os.MkdirAll(filepath.Join(site, "docs", "deep"), 0o750))
	must(os.WriteFile(filepath.Join(site, "docs", "index.html"), []byte("<p>docs</p>"), 0o600))
	must(os.WriteFile(filepath.Join(site, "docs", "deep", "index.html"), []byte("<p>deep</p>"), 0o600))
	if err := os.Symlink("../secret.txt", filepath.Join(site, "link.txt")); err != nil {
		f.Skipf("no symlinks here: %v", err)
	}
	must(os.Symlink("..", filepath.Join(site, "up")))
	// Links inside the tree: to a hidden file, to a hidden folder, and to a file with a placeholder.
	must(os.WriteFile(filepath.Join(site, "placeholder.txt"), []byte("origin "+token.Value("origin")), 0o600))
	must(os.Symlink(".env", filepath.Join(site, "envlink.txt")))
	must(os.Symlink(".well-known", filepath.Join(site, "wk")))
	must(os.Symlink("sub/.git", filepath.Join(site, "gitlink")))
	must(os.Symlink("placeholder.txt", filepath.Join(site, "phlink.txt")))
	must(os.Symlink("../placeholder.txt", filepath.Join(site, "sub", "phlink2.txt")))
	root, err := os.OpenRoot(site)
	must(err)
	f.Cleanup(func() { _ = root.Close() })

	handlers := map[string]http.Handler{}
	for _, mode := range []string{"site", "spa"} {
		m, err := manifest.Parse(strings.NewReader("mode: " + mode + "\nwell_known: [security.txt]\n"))
		must(err)
		s, err := settings.Load(m, nil, settings.Options{})
		must(err)
		app, err := serve.NewApp(root.FS(), s)
		must(err)
		handlers[mode] = serve.Handler(app, serve.OptionsOf(s), slog.New(slog.DiscardHandler), nil)
	}

	for _, seed := range []string{
		"/", "/.env", "/../secret.txt", "/%2e%2e/secret.txt", "/link.txt", "/up/secret.txt", "/sub/.git/config",
		"/.well-known/security.txt", "/.well-known/other.txt", "/sub/page.txt", "//.env", "/sub/../.env", "/.env%00",
		"/.well-known/security.txt/../other.txt", "/\\.env", "/sub//.git/config",
		"/envlink.txt", "/wk/other.txt", "/wk/security.txt", "/gitlink/config", "/phlink.txt", "/sub/phlink2.txt",
		"/docs", "//docs", "/docs/deep", "/docs/deep/..", "/sub/../docs", "/%2Fdocs", "/%5Cdocs", "/up/site/docs", "/docs%00",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, target string) {
		if !strings.HasPrefix(target, "/") || strings.ContainsAny(target, "?#") {
			return
		}
		u, err := url.Parse("http://example.com" + target)
		if err != nil {
			return
		}
		for mode, h := range handlers {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
			req.URL.Path, req.URL.RawPath = u.Path, u.RawPath
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			body := rec.Body.String()
			if strings.Contains(body, token.Marker) {
				t.Fatalf("%s: GET %q serves a placeholder: %q", mode, target, body)
			}
			if strings.Contains(body, "SECRET") {
				t.Fatalf("%s: GET %q leaks a secret: %q", mode, target, body)
			}
			if rec.Code != http.StatusOK && rec.Code != http.StatusNotFound && rec.Code != http.StatusMovedPermanently &&
				rec.Code != http.StatusNotModified && rec.Code != http.StatusRequestedRangeNotSatisfiable {
				t.Fatalf("%s: GET %q = %d", mode, target, rec.Code)
			}
			// A redirect leads to a directory of the site with a slash at its end, on this host.
			if location := rec.Header().Get("Location"); rec.Code == http.StatusMovedPermanently &&
				location != "/docs/" && location != "/docs/deep/" {
				t.Fatalf("%s: GET %q redirects to %q", mode, target, location)
			}
		}
	})
}
