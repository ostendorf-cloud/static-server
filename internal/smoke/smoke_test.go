// SPDX-License-Identifier: Apache-2.0

//go:build smoke

// Package smoke builds the binary, starts it on a directory the way a person does on a machine
// and requests pages. It runs on every system that gets a release. The other tests call the
// packages. This one proves that the built program serves, and that the file system of the
// system gives no second name to a file that must stay private.
package smoke_test

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// buffer is a writer that the test reads while the server writes.
type buffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *buffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *buffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String()
}

// answer is what the server said to one request. A request that failed has the code 0.
type answer struct {
	code   int
	header http.Header
	body   string
}

// request sends one request without following a redirect.
func request(ctx context.Context, method, url string) answer {
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return answer{body: err.Error()}
	}
	client := &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return answer{body: err.Error()}
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return answer{body: err.Error()}
	}
	return answer{code: resp.StatusCode, header: resp.Header, body: string(body)}
}

// buildBinary builds the server into dir and returns its path.
func buildBinary(t *testing.T, dir string) string {
	t.Helper()
	binary := filepath.Join(dir, "static-server")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	build := exec.CommandContext(t.Context(), "go", "build", "-trimpath", "-o", binary, "./cmd/static-server") //nolint:gosec // A path of this test.
	build.Dir = filepath.Join("..", "..")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build the binary: %v\n%s", err, out)
	}
	return binary
}

func TestTheBinaryServesADirectory(t *testing.T) {
	work := t.TempDir()
	binary := buildBinary(t, work)

	site := filepath.Join(work, "site")
	write(t, filepath.Join(work, "secret.txt"), "SECRET-OUTSIDE")
	write(t, filepath.Join(site, "index.html"), "<!doctype html><title>home</title><script>boot()</script><p>home</p>")
	write(t, filepath.Join(site, "docs", "index.html"), "<!doctype html><title>docs</title><p>docs</p>")
	write(t, filepath.Join(site, "assets", "app.js"), "console.log(1)")
	write(t, filepath.Join(site, "static-server.yaml"), "mode: site # SECRET-MANIFEST\ncache:\n  immutable: [assets/]\n")
	write(t, filepath.Join(site, ".env"), "SECRET-DOT")
	write(t, filepath.Join(site, ".git", "config"), "SECRET-DOT")

	run := func(args ...string) (string, error) {
		cmd := exec.CommandContext(t.Context(), binary, args...) //nolint:gosec // The binary this test built.
		// The run takes nothing from the environment of the machine.
		cmd.Env = []string{}
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	command, err := run("version")
	if err != nil || !strings.HasPrefix(command, "static-server ") {
		t.Fatalf("version = %q, %v", command, err)
	}
	if flag, err := run("--version"); err != nil || flag != command {
		t.Fatalf("--version = %q, %v, want %q", flag, err, command)
	}
	if out, err := run("check", site); err != nil || !strings.Contains(out, "ok: mode site, 2 HTML documents") {
		t.Fatalf("check = %q, %v", out, err)
	}

	addr := freeAddr(t)
	var stdout, stderr buffer
	server := exec.CommandContext(t.Context(), binary, "serve", "--listen", addr, site) //nolint:gosec // The binary this test built.
	server.Env = []string{}
	server.Stdout, server.Stderr = &stdout, &stderr
	if err := server.Start(); err != nil {
		t.Fatalf("start the server: %v", err)
	}
	// exited is closed when the server returned. Then waitErr holds how.
	var waitErr error
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		waitErr = server.Wait()
	}()
	t.Cleanup(func() {
		_ = server.Process.Kill() // An error says that the server is gone already.
		<-exited
	})

	base := "http://" + addr
	deadline := time.Now().Add(20 * time.Second)
	for request(t.Context(), http.MethodGet, base+"/healthz").code != http.StatusOK {
		select {
		case <-exited:
			t.Fatalf("the server exited: %v\n%s\n%s", waitErr, stdout.String(), stderr.String())
		case <-time.After(50 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("the server did not answer:\n%s\n%s", stdout.String(), stderr.String())
		}
	}

	t.Run("pages", func(t *testing.T) {
		home := request(t.Context(), http.MethodGet, base+"/")
		if home.code != http.StatusOK || !strings.Contains(home.body, "<p>home</p>") {
			t.Fatalf("GET / = %d %q", home.code, home.body)
		}
		policy := home.header.Get("Content-Security-Policy")
		if !strings.Contains(policy, "script-src 'self' 'sha256-") || strings.Contains(policy, "unsafe-inline") {
			t.Errorf("the policy of the page = %q", policy)
		}
		if home.header.Get("X-Content-Type-Options") != "nosniff" || home.header.Get("X-Request-ID") == "" {
			t.Errorf("the headers of the page = %v", home.header)
		}
		if a := request(t.Context(), http.MethodGet, base+"/docs"); a.code != http.StatusMovedPermanently || a.header.Get("Location") != "/docs/" {
			t.Errorf("GET /docs = %d to %q, want 301 to /docs/", a.code, a.header.Get("Location"))
		}
		if a := request(t.Context(), http.MethodGet, base+"/docs/"); a.code != http.StatusOK || !strings.Contains(a.body, "<p>docs</p>") {
			t.Errorf("GET /docs/ = %d %q", a.code, a.body)
		}
		asset := request(t.Context(), http.MethodGet, base+"/assets/app.js")
		if asset.code != http.StatusOK || asset.body != "console.log(1)" ||
			asset.header.Get("Cache-Control") != "public, max-age=31536000, immutable" {
			t.Errorf("GET /assets/app.js = %d %q %q: the manifest of the directory does not apply", asset.code, asset.body, asset.header.Get("Cache-Control"))
		}
		if a := request(t.Context(), http.MethodPost, base+"/"); a.code != http.StatusMethodNotAllowed {
			t.Errorf("POST / = %d %q, want 405", a.code, a.body)
		}
	})

	// Other names that a file system may know a file by: another case, a dot or a space at the
	// end, a data stream, a short name, a backslash, a device and a drive.
	t.Run("private files", func(t *testing.T) {
		for _, path := range []string{
			"/static-server.yaml", "/STATIC-SERVER.YAML", "/static-server.yaml.", "/static-server.yaml%20", "/static-server.yaml::$DATA",
			"/static-server.yaml:$DATA", "/STATIC~1.YAM", "/STATIC~1.YAML", "/.%5Cstatic-server.yaml", "/docs/..%5Cstatic-server.yaml",
			"/.env", "/.ENV", "/.env.", "/.env%20", "/.env::$DATA", "/ENV~1", "/.git/config", "/.GIT/config", "/GIT~1/config",
			"/.git%5Cconfig", "/docs%5C..%5C.env", "/docs/../.env", "/%2e%2e/secret.txt", "/..%5Csecret.txt", "/..%2Fsecret.txt",
			"/%5C..%5Csecret.txt", "/docs/..%5C..%5Csecret.txt", "/index.html::$DATA", "/index.html.", "/INDEX~1.HTM",
			"/con", "/nul", "/aux.html", "/C:/Windows/win.ini", "/C:%5CWindows%5Cwin.ini", "/%5C%5Clocalhost%5Cc$%5CWindows%5Cwin.ini",
			"/dev/null", "/proc/self/environ", "/etc/passwd",
		} {
			a := request(t.Context(), http.MethodGet, base+path)
			if a.code != http.StatusNotFound || strings.Contains(a.body, "SECRET") || strings.Contains(a.body, "home") {
				t.Errorf("GET %s = %d %q, want 404", path, a.code, a.body)
			}
			if a.code != 0 && a.header.Get("Content-Security-Policy") == "" {
				t.Errorf("GET %s: the answer lacks the policy", path)
			}
		}
	})

	if runtime.GOOS == "windows" {
		// A console event cannot be sent to one process here. The clean stop is tested on the other systems.
		return
	}
	if err := server.Process.Signal(os.Interrupt); err != nil {
		t.Fatalf("signal the server: %v", err)
	}
	select {
	case <-exited:
		if waitErr != nil {
			t.Errorf("the server did not exit with 0: %v\n%s", waitErr, stderr.String())
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the server did not stop")
	}
	if !strings.Contains(stdout.String(), "shutting down") {
		t.Errorf("the log has no shutdown line:\n%s", stdout.String())
	}
}
