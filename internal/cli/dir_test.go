// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/static-server/internal/cli"
)

// folder writes files into a temporary directory and returns it.
func folder(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// output is a writer that a test reads while the server writes.
type output struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (o *output) Write(b []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.Write(b)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.String()
}

// running is a command that runs until its test ends.
type running struct {
	stdout, stderr output
	// done is closed when the command returned. Then code holds its exit code.
	done chan struct{}
	code int
}

// start runs the command until the test ends.
func start(t *testing.T, environ []string, args ...string) *running {
	t.Helper()
	ctx, stop := context.WithCancel(t.Context())
	r := &running{done: make(chan struct{})}
	go func() {
		defer close(r.done)
		r.code = cli.Run(ctx, args, cli.Process{Environ: environ, Stdout: &r.stdout, Stderr: &r.stderr, Version: "1", Revision: "r"})
	}()
	t.Cleanup(func() {
		stop()
		select {
		case <-r.done:
		case <-time.After(15 * time.Second):
			t.Error("the server did not stop")
		}
	})
	return r
}

func status(t *testing.T, url string) (code int, body string) {
	t.Helper()
	resp := waitFor(t, url)
	data, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode, string(data)
}

func TestCheckTakesADirectory(t *testing.T) {
	t.Parallel()
	dir := folder(t, map[string]string{
		"index.html":         "<p>home</p>",
		"static-server.yaml": "mode: spa\nvariables:\n  api_url: {type: url, required: true}\n",
	})
	code, out, errOut := run(t.Context(), t, nil, "check", dir)
	if code != 0 || !strings.Contains(out, "ok: mode spa, 1 HTML documents") {
		t.Errorf("check dir = %d %q %q, want the mode of the manifest in the directory", code, out, errOut)
	}
	// A directory without a manifest is a site without variables.
	plain := folder(t, map[string]string{"index.html": "<p>home</p>"})
	if code, out, errOut := run(t.Context(), t, nil, "check", plain); code != 0 || !strings.Contains(out, "ok: mode site") {
		t.Errorf("check of a directory without a manifest = %d %q %q", code, out, errOut)
	}
	// The argument wins over the variable of the directory.
	if code, out, errOut := run(t.Context(), t, []string{"STATIC_SERVER_DIR=" + plain}, "check", dir); code != 0 || !strings.Contains(out, "mode spa") {
		t.Errorf("check dir with STATIC_SERVER_DIR = %d %q %q", code, out, errOut)
	}
	for name, tt := range map[string]struct {
		args []string
		want string
	}{
		"a directory that does not exist": {[]string{filepath.Join(dir, "nope")}, "site directory"},
		"a file as the directory":         {[]string{filepath.Join(dir, "index.html")}, "site directory"},
		"a manifest that does not exist":  {[]string{"--manifest", filepath.Join(dir, "nope.yaml"), dir}, "manifest"},
		"a mode that is none":             {[]string{"--mode", "nope", dir}, "MODE"},
		"a listen address that is none":   {[]string{"--listen", "nope", dir}, "LISTEN_ADDR"},
		"a public address with code":      {[]string{"--public-url", "javascript:alert(1)", dir}, "PUBLIC_URL"},
		"a value with code":               {[]string{"--var", `api_url=https://example.com/"><script>`, dir}, "VAR_API_URL"},
		"a variable that is not declared": {[]string{"--var", "typo=x", dir}, "VAR_TYPO"},
		"a log level that is none":        {[]string{"--log-level", "loud", dir}, "LOG_LEVEL"},
		"a certificate without its key":   {[]string{"--tls-cert", "tls.crt", dir}, "TLS_KEY_FILE"},
		"a boolean that is none":          {[]string{"--noindex=1x", dir}, "usage"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			code, _, errOut := run(t.Context(), t, nil, append([]string{"check"}, tt.args...)...)
			if code == 0 || !strings.Contains(errOut, tt.want) {
				t.Errorf("check %v = %d %q, want a failure with %q", tt.args, code, errOut, tt.want)
			}
		})
	}
}

func TestAFlagWinsOverItsVariable(t *testing.T) {
	t.Parallel()
	environ := site(t, "mode: site\nvariables:\n  owner: {type: text}\n", map[string]string{"index.html": "<p>x</p>"},
		"STATIC_SERVER_MODE=site", "STATIC_SERVER_VAR_OWNER=<b>")
	// The variable alone fails, because its value is not plain text.
	if code, _, errOut := run(t.Context(), t, environ, "check"); code != 1 || !strings.Contains(errOut, "VAR_OWNER") {
		t.Fatalf("check with a bad variable = %d %q", code, errOut)
	}
	code, out, errOut := run(t.Context(), t, environ, "check", "--mode", "spa", "--var", "owner=Example")
	if code != 0 || !strings.Contains(out, "ok: mode spa") {
		t.Errorf("check with flags = %d %q %q, want the mode and the value of the flags", code, out, errOut)
	}
}

// TestServeWithoutADirectoryIsUnchanged starts the server the way the image does, with flags
// in place of two variables. A file named like a manifest inside the site is an ordinary file.
func TestServeWithoutADirectoryIsUnchanged(t *testing.T) {
	t.Parallel()
	addr := freeAddr(t)
	environ := site(t, "robots: {noindex: true}\n", map[string]string{"index.html": "<p>hello</p>", "static-server.yaml": "public: file\n"})
	start(t, environ, "serve", "--listen", addr, "--log-level", "debug")
	if code, body := status(t, "http://"+addr+"/"); code != http.StatusOK || body != "<p>hello</p>" {
		t.Errorf("GET / = %d %q", code, body)
	}
	if code, body := status(t, "http://"+addr+"/static-server.yaml"); code != http.StatusOK || body != "public: file\n" {
		t.Errorf("GET /static-server.yaml without a directory argument = %d %q, want the file as before", code, body)
	}
}

func TestServeADirectory(t *testing.T) {
	t.Parallel()
	const secret = "MANIFEST-CONTENT"
	dir := folder(t, map[string]string{
		"index.html":         "<p>home</p>",
		"docs/index.html":    "<p>docs</p>",
		"static-server.yaml": "mode: spa # " + secret + "\nwell_known: [security.txt]\n",
		"conf/other.yaml":    "mode: site # " + secret + "\n",
	})
	links := true
	for name, target := range map[string]string{
		"copy.yaml":      "static-server.yaml",
		"docs/copy.yaml": "../static-server.yaml",
		"other.txt":      "conf/other.yaml",
	} {
		if err := os.Symlink(target, filepath.Join(dir, filepath.FromSlash(name))); err != nil {
			links = false
		}
	}
	paths := []string{
		"/static-server.yaml", "/STATIC-SERVER.YAML", "/Static-Server.yaml", "/./static-server.yaml", "/docs/../static-server.yaml",
		"//static-server.yaml", "/static-server.yaml/", "/static%2dserver.yaml", "/static-server.yaml%00", "/static-server.yaml.gz",
		"/copy.yaml", "/docs/copy.yaml",
	}

	t.Run("the manifest of the directory", func(t *testing.T) {
		t.Parallel()
		addr := freeAddr(t)
		// The directory argument wins over the variable, and the manifest comes from the directory.
		start(t, []string{"STATIC_SERVER_DIR=" + t.TempDir()}, "serve", "--listen", addr, dir)
		if code, body := status(t, "http://"+addr+"/some/route"); code != http.StatusOK || body != "<p>home</p>" {
			t.Errorf("GET /some/route = %d %q, want the index: the manifest says spa", code, body)
		}
		for _, path := range paths {
			if code, body := status(t, "http://"+addr+path); strings.Contains(body, secret) || (code != http.StatusNotFound && body != "<p>home</p>") {
				t.Errorf("GET %s = %d %q, want no manifest", path, code, body)
			}
		}
		// Another file of that type is an ordinary file.
		if code, body := status(t, "http://"+addr+"/conf/other.yaml"); code != http.StatusOK || !strings.Contains(body, "mode: site") {
			t.Errorf("GET /conf/other.yaml = %d %q", code, body)
		}
	})

	t.Run("a named manifest inside the directory", func(t *testing.T) {
		t.Parallel()
		addr := freeAddr(t)
		start(t, nil, "serve", "--listen", addr, "--manifest", filepath.Join(dir, "conf", "other.yaml"), dir)
		if code, _ := status(t, "http://"+addr+"/some/route"); code != http.StatusNotFound {
			t.Errorf("GET /some/route = %d, want 404: the named manifest says site", code)
		}
		for _, path := range append(paths, "/conf/other.yaml", "/conf/OTHER.yaml", "/other.txt") {
			if code, body := status(t, "http://"+addr+path); code != http.StatusNotFound || strings.Contains(body, secret) {
				t.Errorf("GET %s = %d %q, want 404", path, code, body)
			}
		}
	})

	if !links {
		t.Log("this system has no links: the paths through a link were not there")
	}
}

// TestServeADirectoryListensOnLoopback starts the server with a directory and no address. It
// must take 127.0.0.1:3000. When another process holds the port, the error names that address,
// which proves the same default.
func TestServeADirectoryListensOnLoopback(t *testing.T) {
	t.Parallel()
	dir := folder(t, map[string]string{"index.html": "<p>home</p>"})
	r := start(t, []string{"STATIC_SERVER_LISTEN_ADDR= "}, "serve", dir)
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(r.stdout.String(), `"msg":"listening","addr":"127.0.0.1:3000"`) {
		select {
		case <-r.done:
			if r.code != 1 || !strings.Contains(r.stderr.String(), "listen on 127.0.0.1:3000") {
				t.Fatalf("serve dir = %d %q %q, want the address 127.0.0.1:3000", r.code, r.stdout.String(), r.stderr.String())
			}
			return
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("the server did not start: %q %q", r.stdout.String(), r.stderr.String())
		}
	}
}
