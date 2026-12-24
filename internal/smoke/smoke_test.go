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

// listenAttempts is how often a test starts the server before it gives up.
const listenAttempts = 5

// freeAddr returns an address whose port was free a moment ago. Another process can take the
// port before the server binds it, so a test repeats the start with a new address.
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

// process is a server that runs until its test ends.
type process struct {
	cmd            *exec.Cmd
	stdout, stderr buffer
	// exited is closed when the server returned. Then err holds how.
	exited chan struct{}
	err    error
}

// serveOnFree serves site on a free address and returns when the server listens there. When the
// port was taken before the server bound it, the start is repeated with a new address.
func serveOnFree(t *testing.T, binary, site string) (*process, string) {
	t.Helper()
	for range listenAttempts {
		addr := freeAddr(t)
		p := &process{exited: make(chan struct{})}
		p.cmd = exec.CommandContext(t.Context(), binary, "serve", "--listen", addr, site) //nolint:gosec // The binary this test built.
		p.cmd.Env = []string{}
		p.cmd.Stdout, p.cmd.Stderr = &p.stdout, &p.stderr
		if err := p.cmd.Start(); err != nil {
			t.Fatalf("start the server: %v", err)
		}
		go func() {
			defer close(p.exited)
			p.err = p.cmd.Wait()
		}()
		t.Cleanup(func() {
			_ = p.cmd.Process.Kill() // An error says that the server is gone already.
			<-p.exited
		})
		if p.listens(t, addr) {
			return p, addr
		}
		t.Logf("the port of %s was taken before the server listened, trying again", addr)
	}
	t.Fatalf("the server found no free port in %d attempts", listenAttempts)
	return nil, ""
}

// listens waits until the server logs that it listens on addr. It returns false when the server
// exited because it could not bind addr.
func (p *process) listens(t *testing.T, addr string) bool {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !strings.Contains(p.stdout.String(), `"msg":"listening","addr":"`+addr+`"`) {
		select {
		case <-p.exited:
			if strings.Contains(p.stderr.String(), "listen on "+addr+": ") {
				return false
			}
			t.Fatalf("the server exited: %v\n%s\n%s", p.err, p.stdout.String(), p.stderr.String())
		case <-time.After(50 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("the server does not listen on %s:\n%s\n%s", addr, p.stdout.String(), p.stderr.String())
		}
	}
	return true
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

	server, addr := serveOnFree(t, binary, site)
	base := "http://" + addr
	if a := request(t.Context(), http.MethodGet, base+"/healthz"); a.code != http.StatusOK {
		t.Fatalf("GET /healthz = %d %q", a.code, a.body)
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
	if err := server.cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatalf("signal the server: %v", err)
	}
	select {
	case <-server.exited:
		if server.err != nil {
			t.Errorf("the server did not exit with 0: %v\n%s", server.err, server.stderr.String())
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the server did not stop")
	}
	if !strings.Contains(server.stdout.String(), "shutting down") {
		t.Errorf("the log has no shutdown line:\n%s", server.stdout.String())
	}
}
