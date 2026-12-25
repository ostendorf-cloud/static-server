// SPDX-License-Identifier: Apache-2.0

package serve_test

import (
	"bufio"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/ostendorf-cloud/static-server/internal/manifest"
	"github.com/ostendorf-cloud/static-server/internal/serve"
	"github.com/ostendorf-cloud/static-server/internal/settings"
)

func TestNoDirectoryListing(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"site", "spa"} {
		h := build(t, siteFiles(), "mode: "+mode+"\n", nil)
		for _, target := range []string{"/empty", "/empty/", "/assets/", "/assets", "/.well-known/", "/guide/../empty/"} {
			r := get(t, h, target)
			if strings.Contains(r.body, "readme.txt") || strings.Contains(r.body, "app.abc123.js") || strings.Contains(r.body, "security.txt") {
				t.Errorf("%s %s lists a directory: %q", mode, target, r.body)
			}
			if mode == "site" && r.Code != http.StatusNotFound {
				t.Errorf("site %s = %d, want 404", target, r.Code)
			}
		}
	}
}

func TestPathTraversalIsRefused(t *testing.T) {
	t.Parallel()
	h := build(t, siteFiles(), "", nil)
	for _, target := range []string{
		"/../.env", "/%2e%2e/.env", "/%2E%2E/%2Eenv", "/a/../../.env", "/guide/..%2f.env", "/..%5c.env", "/%2e%2e%2f.env",
		"//.env", "/guide//../.env", "/%00.env", "/.env%00.html", "/guide/%2e%2e/.env", "/.%2e/.env", "/./.env",
		"/guide/.hidden", "/%2eenv", "/.env/", "/.git/config", "/.git%2fconfig", "/guide/..;/.env",
	} {
		r := do(t, h, http.MethodGet, target, nil)
		if strings.Contains(r.body, "SECRET") {
			t.Errorf("GET %s leaks a secret: %q", target, r.body)
		}
		if r.Code == http.StatusOK {
			t.Errorf("GET %s = 200, want a refusal", target)
		}
	}
}

func TestASymlinkOutOfTheRootIsNotFollowed(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	if err := os.WriteFile(filepath.Join(parent, "secret.txt"), []byte("SECRET-OUTSIDE"), 0o600); err != nil {
		t.Fatal(err)
	}
	site := filepath.Join(parent, "site")
	if err := os.Mkdir(site, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(site, "index.html"), []byte("<p>x</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"link.txt": "../secret.txt", "dirlink": ".."} {
		if err := os.Symlink(target, filepath.Join(site, name)); err != nil {
			t.Skipf("no symlinks here: %v", err)
		}
	}
	root, err := os.OpenRoot(site)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })

	s, err := settings.Load(manifest.Manifest{Mode: "site", Limits: manifest.DefaultLimits()}, nil, settings.Options{})
	if err != nil {
		t.Fatal(err)
	}
	app, err := serve.NewApp(root.FS(), s)
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	h := serve.Handler(app, serve.OptionsOf(s), slog.New(slog.DiscardHandler), nil)
	for _, target := range []string{"/link.txt", "/dirlink/secret.txt", "/dirlink/"} {
		if r := get(t, h, target); strings.Contains(r.body, "SECRET") || r.Code == http.StatusOK {
			t.Errorf("GET %s = %d %q, want a refusal", target, r.Code, r.body)
		}
	}
}

func TestDotfilesAreRefusedAndWellKnownIsAnOptIn(t *testing.T) {
	t.Parallel()
	closed := build(t, siteFiles(), "", nil)
	for _, target := range []string{"/.env", "/.git/config", "/guide/.hidden", "/.well-known/security.txt", "/.well-known/other.txt"} {
		if r := get(t, closed, target); r.Code != http.StatusNotFound || strings.Contains(r.body, "SECRET") {
			t.Errorf("GET %s = %d, want 404", target, r.Code)
		}
	}
	open := build(t, siteFiles(), "well_known: [security.txt]\n", nil)
	if r := get(t, open, "/.well-known/security.txt"); r.Code != http.StatusOK || !strings.Contains(r.body, "Contact:") {
		t.Errorf("a listed name = %d %q", r.Code, r.body)
	}
	for _, target := range []string{"/.well-known/other.txt", "/.well-known/", "/.well-known", "/.well-known/security.txt/../other.txt", "/.env", "/.well-known/.env"} {
		if r := get(t, open, target); r.Code == http.StatusOK || strings.Contains(r.body, "SECRET") {
			t.Errorf("GET %s = %d %q, want a refusal", target, r.Code, r.body)
		}
	}
}

func TestWellKnownNeverFallsBackToTheIndex(t *testing.T) {
	t.Parallel()
	h := build(t, siteFiles(), "mode: spa\nwell_known: [acme-challenge]\n", nil)
	if r := get(t, h, "/.well-known/acme-challenge/token"); r.Code != http.StatusNotFound {
		t.Errorf("a missing challenge = %d, want 404 and no index", r.Code)
	}
}

func TestOnlyGetAndHeadAreAllowed(t *testing.T) {
	t.Parallel()
	h := build(t, siteFiles(), "", nil)
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodOptions, http.MethodTrace, http.MethodConnect, "PROPFIND", "BREW"} {
		r := do(t, h, method, "/", nil)
		if r.Code != http.StatusMethodNotAllowed || r.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s = %d, Allow %q, want 405 with Allow: GET, HEAD", method, r.Code, r.Header().Get("Allow"))
		}
	}
	if r := do(t, h, http.MethodHead, "/", nil); r.Code != http.StatusOK || r.body != "" {
		t.Errorf("HEAD = %d with %d body bytes", r.Code, len(r.body))
	}
}

func TestEveryAnswerCarriesTheSecurityHeaders(t *testing.T) {
	t.Parallel()
	h := build(t, siteFiles(), "robots: {noindex: true}\nheaders: {Permissions-Policy: 'geolocation=()'}\n", nil)
	for _, tt := range []struct {
		method, target string
		code           int
	}{
		{http.MethodGet, "/", 200},
		{http.MethodGet, "/guide", 301},
		{http.MethodGet, "/guide/", 200},
		{http.MethodGet, "/assets/app.abc123.js", 200},
		{http.MethodGet, "/robots.txt", 200},
		{http.MethodGet, "/missing", 404},
		{http.MethodGet, "/missing.js", 404},
		{http.MethodGet, "/.env", 404},
		{http.MethodPost, "/", 405},
		{http.MethodGet, "/healthz", 200},
	} {
		r := do(t, h, tt.method, tt.target, nil)
		if r.Code != tt.code {
			t.Errorf("%s %s = %d, want %d", tt.method, tt.target, r.Code, tt.code)
		}
		csp := r.Header().Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'self'", "object-src 'none'", "frame-ancestors 'none'", "base-uri 'self'"} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s %s: policy %q lacks %q", tt.method, tt.target, csp, want)
			}
		}
		if strings.Contains(csp, "unsafe-inline") || strings.Contains(csp, "unsafe-eval") {
			t.Errorf("%s %s: unsafe policy %q", tt.method, tt.target, csp)
		}
		for name, want := range map[string]string{
			"X-Content-Type-Options":     "nosniff",
			"Referrer-Policy":            "same-origin",
			"Cross-Origin-Opener-Policy": "same-origin",
			"X-Robots-Tag":               "noindex, nofollow",
			"Permissions-Policy":         "geolocation=()",
		} {
			if got := r.Header().Get(name); got != want {
				t.Errorf("%s %s: %s = %q, want %q", tt.method, tt.target, name, got, want)
			}
		}
		if r.Header().Get("X-Request-ID") == "" {
			t.Errorf("%s %s: no X-Request-ID", tt.method, tt.target)
		}
		if r.Header().Get("Strict-Transport-Security") != "" {
			t.Errorf("%s %s: HSTS over plain HTTP", tt.method, tt.target)
		}
	}
}

func TestNoIndexIsOffByDefault(t *testing.T) {
	t.Parallel()
	if got := get(t, build(t, siteFiles(), "", nil), "/").Header().Get("X-Robots-Tag"); got != "" {
		t.Errorf("X-Robots-Tag = %q, want none", got)
	}
	if got := get(t, build(t, siteFiles(), "", map[string]string{"NOINDEX": "true"}), "/").Header().Get("X-Robots-Tag"); got == "" {
		t.Error("the environment did not turn X-Robots-Tag on")
	}
}

func TestStrictTransportSecurityBehindATLSProxy(t *testing.T) {
	t.Parallel()
	h := build(t, siteFiles(), "", map[string]string{"BEHIND_TLS_PROXY": "true"})
	if got := get(t, h, "/").Header().Get("Strict-Transport-Security"); got != "max-age=31536000; includeSubDomains" {
		t.Errorf("Strict-Transport-Security = %q", got)
	}
}

func TestStrictTransportSecurityOverTLS(t *testing.T) {
	t.Parallel()
	h := build(t, siteFiles(), "", nil)
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	req.TLS = &tls.ConnectionState{}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if got := rec.Header().Get("Strict-Transport-Security"); got != "max-age=31536000; includeSubDomains" {
		t.Errorf("Strict-Transport-Security = %q", got)
	}
}

func TestInlineCodeGetsItsHashAndNothingElse(t *testing.T) {
	t.Parallel()
	h := build(t, siteFiles(), "", nil)
	home := get(t, h, "/").Header().Get("Content-Security-Policy")
	other := get(t, h, "/guide/").Header().Get("Content-Security-Policy")
	if !strings.Contains(home, "script-src 'self' 'sha256-") || strings.Contains(other, "script-src 'self' 'sha256-") {
		t.Errorf("hashes: home %q, guide %q", home, other)
	}
}

func TestEveryDocumentAllowsTheStylesOfTheSite(t *testing.T) {
	t.Parallel()
	files := siteFiles()
	files["guide/index.html"] = &fstest.MapFile{Data: []byte("<style>guide{}</style>")}
	files[".drafts/index.html"] = &fstest.MapFile{Data: []byte("<style>draft{}</style>")}
	h := build(t, files, "", nil)
	source := func(style string) string {
		sum := sha256.Sum256([]byte(style))
		return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	}
	for _, target := range []string{"/", "/guide/", "/missing", "/.drafts/", "/assets/app.abc123.js"} {
		policy := get(t, h, target).Header().Get("Content-Security-Policy")
		if strings.Contains(policy, source("draft{}")) {
			t.Errorf("GET %s allows the style of a hidden page: %s", target, policy)
		}
		// The page 404.html is the body of /missing and of the hidden address.
		if want := !strings.HasSuffix(target, ".js"); strings.Contains(policy, source("guide{}")) != want {
			t.Errorf("GET %s: the style of /guide/ allowed %v, want %v: %s", target, !want, want, policy)
		}
	}
}

func TestANotModifiedPageGetsTheStylesOfTheSite(t *testing.T) {
	t.Parallel()
	files := siteFiles()
	before := get(t, build(t, files, "", nil), "/")
	files["guide/index.html"] = &fstest.MapFile{Data: []byte("<style>new{}</style>")}
	after := do(t, build(t, files, "", nil), http.MethodGet, "/", map[string]string{"If-None-Match": before.Header().Get("ETag")})
	if after.Code != http.StatusNotModified {
		t.Fatalf("GET / = %d, want 304", after.Code)
	}
	sum := sha256.Sum256([]byte("new{}"))
	want := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	if policy := after.Header().Get("Content-Security-Policy"); !strings.Contains(policy, want) {
		t.Errorf("the 304 lacks the new style: %s", policy)
	}
}

func TestLimitsAndTimeouts(t *testing.T) {
	t.Parallel()
	srv := serve.NewServer(":0", http.NotFoundHandler(), slog.New(slog.DiscardHandler))
	if srv.ReadHeaderTimeout <= 0 || srv.ReadHeaderTimeout > 10*time.Second ||
		srv.ReadTimeout <= 0 || srv.ReadTimeout > 30*time.Second ||
		srv.IdleTimeout <= 0 || srv.IdleTimeout > 2*time.Minute ||
		srv.MaxHeaderBytes <= 0 || srv.MaxHeaderBytes > 16<<10 {
		t.Errorf("limits are loose: %+v", srv)
	}
}

func TestAnOversizedHeaderIsRefused(t *testing.T) {
	t.Parallel()
	h := build(t, siteFiles(), "", nil)
	srv := serve.NewServer("", h, slog.New(slog.DiscardHandler))
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+ln.Addr().String()+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Big", strings.Repeat("a", 32<<10))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusRequestHeaderFieldsTooLarge {
		t.Errorf("status = %d, want 431", resp.StatusCode)
	}
}

func TestASlowHeaderIsCut(t *testing.T) {
	t.Parallel()
	h := build(t, siteFiles(), "", nil)
	srv := serve.NewServer("", h, slog.New(slog.DiscardHandler))
	// The shipped value is checked above. This run uses a short one to see the cut.
	srv.ReadHeaderTimeout = 200 * time.Millisecond
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.Write([]byte("GET / HTTP/1.1\r\nHost: x\r\nX-Slow: ")); err != nil {
		t.Fatal(err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	// The server closes the connection, possibly after a 408 answer.
	if _, err := io.ReadAll(conn); err != nil {
		t.Errorf("the connection was not closed by the server: %v", err)
	}
}

func TestHealthAnswersAtTheRootAndBelowTheBasePath(t *testing.T) {
	t.Parallel()
	h := build(t, siteFiles(), "", map[string]string{"PUBLIC_URL": "https://example.com/app"})
	for _, target := range []string{"/healthz", "/app/healthz"} {
		if r := get(t, h, target); r.Code != http.StatusOK || r.body != `{"status":"ok"}` {
			t.Errorf("GET %s = %d %q", target, r.Code, r.body)
		}
	}
}

// rawStatus sends a request whose request line and headers have exactly total bytes, and returns the status.
func rawStatus(t *testing.T, addr string, total int) int {
	t.Helper()
	const lineAndHost = "GET / HTTP/1.1\r\nHost: x\r\nX-Pad: "
	const end = "\r\n\r\n"
	pad := total - len(lineAndHost) - len(end)
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := io.WriteString(conn, lineAndHost+strings.Repeat("a", pad)+end); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatalf("no answer for %d bytes: %v", total, err)
	}
	var status int
	if _, err := fmt.Sscanf(line, "HTTP/1.1 %d", &status); err != nil {
		t.Fatalf("bad status line %q", line)
	}
	return status
}

// The request line and the headers together have 16 KiB, as the documentation says: 16 KiB passes,
// one byte more answers 431.
func TestTheHeaderLimitIsExactlyTheDocumentedOne(t *testing.T) {
	t.Parallel()
	h := build(t, siteFiles(), "", nil)
	srv := serve.NewServer("", h, slog.New(slog.DiscardHandler))
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	if got := rawStatus(t, ln.Addr().String(), serve.HeaderLimit); got != http.StatusOK {
		t.Errorf("%d bytes answered %d, want 200", serve.HeaderLimit, got)
	}
	if got := rawStatus(t, ln.Addr().String(), serve.HeaderLimit+1); got != http.StatusRequestHeaderFieldsTooLarge {
		t.Errorf("%d bytes answered %d, want 431", serve.HeaderLimit+1, got)
	}
	if got := rawStatus(t, ln.Addr().String(), 100); got != http.StatusOK {
		t.Errorf("a small request answered %d", got)
	}
}
