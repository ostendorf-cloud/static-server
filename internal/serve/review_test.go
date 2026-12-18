// SPDX-License-Identifier: Apache-2.0

package serve_test

import (
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/netutil"

	"github.com/ostendorf-cloud/static-server/internal/manifest"
	"github.com/ostendorf-cloud/static-server/internal/metrics"
	"github.com/ostendorf-cloud/static-server/internal/serve"
	"github.com/ostendorf-cloud/static-server/internal/settings"
	"github.com/ostendorf-cloud/static-server/internal/token"
)

func write(t testing.TB, root, name, content string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func link(t testing.TB, root, name, target string) {
	t.Helper()
	path := filepath.Join(root, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
}

// onDisk serves a real directory the way the binary does, through a root.
func onDisk(t testing.TB, dir, manifestText string, env map[string]string) http.Handler {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	m, err := manifest.Parse(strings.NewReader(manifestText))
	if err != nil {
		t.Fatal(err)
	}
	full := map[string]string{}
	for k, v := range env {
		full[settings.Prefix+k] = v
	}
	s, err := settings.Load(m, full, settings.Options{})
	if err != nil {
		t.Fatal(err)
	}
	app, err := serve.NewApp(root.FS(), s)
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	return serve.Handler(app, serve.OptionsOf(s), slog.New(slog.NewJSONHandler(io.Discard, nil)), nil)
}

func TestALinkInTheTreeFollowsEveryRule(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, dir, "index.html", "<p>home</p>")
	write(t, dir, ".env", "SECRET-DOT")
	write(t, dir, ".secret/page.html", "SECRET-IN-HIDDEN-DIR")
	write(t, dir, "real.txt", "origin is "+token.Value("origin"))
	write(t, dir, "sub/page.html", "<p>sub "+token.Value("origin")+"</p>")
	write(t, dir, "sub/index.html", "<p>sub index</p>")
	link(t, dir, "envlink.txt", ".env")
	link(t, dir, "link.txt", "real.txt")
	link(t, dir, "chain.txt", "link.txt")
	link(t, dir, "dirlink", "sub")
	link(t, dir, "hiddenlink", ".secret")
	link(t, dir, "nested/deep.txt", "../real.txt")
	link(t, dir, "loop-a", "loop-b")
	link(t, dir, "loop-b", "loop-a")
	link(t, dir, "up", "..")
	link(t, dir, "absolute.txt", filepath.Join(dir, "real.txt"))
	link(t, dir, ".hidden-name.txt", "real.txt")
	link(t, dir, "visible-hidden", ".hidden-name.txt")
	h := onDisk(t, dir, "", map[string]string{"PUBLIC_URL": "https://example.com"})

	for _, target := range []string{"/envlink.txt", "/hiddenlink/page.html", "/hiddenlink", "/loop-a", "/up/", "/absolute.txt", "/.hidden-name.txt", "/.env"} {
		if r := get(t, h, target); r.Code == http.StatusOK || strings.Contains(r.body, "SECRET") {
			t.Errorf("GET %s = %d %q, want a refusal", target, r.Code, r.body)
		}
	}
	for target, want := range map[string]string{
		"/link.txt":          "origin is https://example.com",
		"/chain.txt":         "origin is https://example.com",
		"/nested/deep.txt":   "origin is https://example.com",
		"/dirlink/page.html": "<p>sub https://example.com</p>",
		"/dirlink/":          "<p>sub index</p>",
		"/dirlink":           "<p>sub index</p>",
	} {
		if r := get(t, h, target); r.Code != http.StatusOK || r.body != want {
			t.Errorf("GET %s = %d %q, want %q", target, r.Code, r.body, want)
		}
	}
	if r := get(t, h, "/link.txt"); strings.Contains(r.body, token.Marker) {
		t.Error("a link served its target with the placeholder")
	}
}

// A mounted ConfigMap or Secret has hidden folders and links, and its visible names must keep working.
func TestAKubernetesMountWorks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, dir, "index.html", "<p>home</p>")
	write(t, dir, "mount/..2026_12_18_10_00_00.123/config.txt", "setting "+token.Value("origin"))
	write(t, dir, "mount/..2026_12_18_10_00_00.123/.hidden", "SECRET-HIDDEN-IN-MOUNT")
	link(t, dir, "mount/..data", "..2026_12_18_10_00_00.123")
	link(t, dir, "mount/config.txt", "..data/config.txt")
	link(t, dir, "mount/hidden-view", "..data/.hidden")
	h := onDisk(t, dir, "", map[string]string{"PUBLIC_URL": "https://example.com"})
	if r := get(t, h, "/mount/config.txt"); r.Code != http.StatusOK || r.body != "setting https://example.com" {
		t.Errorf("GET /mount/config.txt = %d %q", r.Code, r.body)
	}
	for _, target := range []string{"/mount/..data/config.txt", "/mount/..2026_12_18_10_00_00.123/config.txt", "/mount/hidden-view", "/mount/..data/.hidden"} {
		if r := get(t, h, target); r.Code == http.StatusOK || strings.Contains(r.body, "SECRET") {
			t.Errorf("GET %s = %d %q, want a refusal", target, r.Code, r.body)
		}
	}
}

func TestALinkToANameBelowWellKnownNeedsTheList(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, dir, "index.html", "x")
	write(t, dir, ".well-known/security.txt", "Contact: x")
	link(t, dir, "contact.txt", ".well-known/security.txt")
	if r := get(t, onDisk(t, dir, "", nil), "/contact.txt"); r.Code == http.StatusOK {
		t.Errorf("a link into .well-known without the list = %d", r.Code)
	}
	if r := get(t, onDisk(t, dir, "well_known: [security.txt]\n", nil), "/contact.txt"); r.Code != http.StatusOK {
		t.Errorf("a link to a listed name = %d", r.Code)
	}
}

func TestThe404PageIsNotServedAsAPage(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"site", "spa"} {
		h := build(t, siteFiles(), "mode: "+mode+"\n", nil)
		r := get(t, h, "/404.html")
		if r.Code != http.StatusNotFound {
			t.Errorf("%s: GET /404.html = %d, want 404", mode, r.Code)
		}
	}
	if r := get(t, build(t, siteFiles(), "", nil), "/missing"); !strings.Contains(r.body, "gone") {
		t.Error("the page 404.html is no longer the body of a 404")
	}
}

func TestHSTSIncludeSubdomainsIsASetting(t *testing.T) {
	t.Parallel()
	on := get(t, build(t, siteFiles(), "", map[string]string{"BEHIND_TLS_PROXY": "true"}), "/")
	off := get(t, build(t, siteFiles(), "hsts: {include_subdomains: false}\n", map[string]string{"BEHIND_TLS_PROXY": "true"}), "/")
	if got := on.Header().Get("Strict-Transport-Security"); got != "max-age=31536000; includeSubDomains" {
		t.Errorf("default = %q", got)
	}
	if got := off.Header().Get("Strict-Transport-Security"); got != "max-age=31536000" {
		t.Errorf("off = %q", got)
	}
}

func TestTheMetricsPortHasHeaders(t *testing.T) {
	t.Parallel()
	rec := httptest.NewRecorder()
	serve.MetricsHandler(metrics.New().Mux()).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for name, want := range map[string]string{
		"Content-Security-Policy": "default-src 'none'; frame-ancestors 'none'", "X-Content-Type-Options": "nosniff",
		"Cache-Control": "no-store", "Referrer-Policy": "no-referrer",
	} {
		if got := rec.Header().Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
	if !strings.Contains(rec.Body.String(), "go_goroutines") {
		t.Error("the metrics answer has no content")
	}
	notFound := httptest.NewRecorder()
	serve.MetricsHandler(metrics.New().Mux()).ServeHTTP(notFound, httptest.NewRequest(http.MethodGet, "/other", nil))
	if notFound.Header().Get("Content-Security-Policy") == "" {
		t.Error("an error answer of the metrics port has no headers")
	}
}

func TestHTTP2StreamsAreLimited(t *testing.T) {
	t.Parallel()
	srv := serve.NewServer(":0", http.NotFoundHandler(), slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if srv.HTTP2 == nil || srv.HTTP2.MaxConcurrentStreams <= 0 || srv.HTTP2.MaxConcurrentStreams > 250 {
		t.Errorf("HTTP2 = %+v", srv.HTTP2)
	}
}

// A client that reads slowly must not hold the response past the time its size allows, whatever
// it does. The handler writes 64 MiB and the client reads a few bytes a second.
func TestASlowReaderIsCut(t *testing.T) {
	t.Parallel()
	failed := make(chan time.Duration, 1)
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		const size = 64 << 20
		w.Header().Set("Content-Length", "67108864")
		chunk := make([]byte, 64<<10)
		start := time.Now()
		for written := 0; written < size; written += len(chunk) {
			if _, err := w.Write(chunk); err != nil {
				failed <- time.Since(start)
				return
			}
		}
		failed <- 0
	})
	addr := handlerWithLimits(t, handler, 300*time.Millisecond, 128<<20)
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: x\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	go func() {
		buf := make([]byte, 16)
		for {
			if _, err := conn.Read(buf); err != nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()
	select {
	case elapsed := <-failed:
		if elapsed == 0 || elapsed > 3*time.Second {
			t.Errorf("the write ended after %v, want an error near the 500 ms the size allows", elapsed)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a slow reader held the response for ten seconds")
	}
}

func TestOpenConnectionsAreCapped(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := serve.NewServer("", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }), slog.New(slog.NewJSONHandler(io.Discard, nil)))
	go func() { _ = srv.Serve(netutil.LimitListener(ln, 2)) }()
	t.Cleanup(func() { _ = srv.Close() })
	var held []net.Conn
	for range 2 {
		c, err := net.Dial("tcp", ln.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, c)
		if _, err := io.WriteString(c, "GET / HTTP/1.1\r\nHost: x\r\n"); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, c := range held {
			_ = c.Close()
		}
	})
	third, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = third.Close() }()
	_, _ = io.WriteString(third, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
	_ = third.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	if n, _ := third.Read(make([]byte, 16)); n != 0 {
		t.Error("a third connection was served although the cap is two")
	}
}

// handlerWithLimits serves a handler through the response limits of the server and returns the address.
func handlerWithLimits(t *testing.T, inner http.Handler, floor time.Duration, rate int) string {
	t.Helper()
	wrapped := serve.WithResponseLimits(inner, floor, rate)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := serve.NewServer("", wrapped, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String()
}
