// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/static-server/internal/cli"
	"github.com/ostendorf-cloud/static-server/internal/csp"
	"github.com/ostendorf-cloud/static-server/internal/token"
)

// site writes a site and a manifest into a temporary directory and returns the environment for them.
func site(t *testing.T, manifest string, files map[string]string, extra ...string) []string {
	t.Helper()
	dir := t.TempDir()
	public := filepath.Join(dir, "public")
	for name, content := range files {
		path := filepath.Join(public, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	manifestFile := filepath.Join(dir, "static-server.yaml")
	if err := os.WriteFile(manifestFile, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	return append([]string{"PATH=/bin", "STATIC_SERVER_DIR=" + public, "STATIC_SERVER_MANIFEST=" + manifestFile}, extra...)
}

func run(ctx context.Context, t *testing.T, environ []string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = cli.Run(ctx, args, cli.Process{Environ: environ, Stdout: &out, Stderr: &errOut, Version: "1.2.3", Revision: "abc"})
	return code, out.String(), errOut.String()
}

func TestUsageAndVersion(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{
		nil,
		{"serve", "now", "then"},
		{"serve", "--unknown"},
		{"serve", "--help"},
		{"check", "--listen", ":1", "--listen", ":2"},
		{"healthcheck", "now"},
		{"version", "--listen", ":1"},
		{"unknown"},
		{"--version", "now"},
		{"--help", "now"},
		{"help", "now"},
		{"-h", "now"},
		{"-v"},
	} {
		if code, _, stderr := run(t.Context(), t, nil, args...); code != 2 || !strings.Contains(stderr, "usage") {
			t.Errorf("%v = %d %q, want 2 and the usage", args, code, stderr)
		}
	}
	for _, arg := range []string{"version", "--version"} {
		if code, out, errOut := run(t.Context(), t, nil, arg); code != 0 || out != "static-server 1.2.3 (abc)\n" || errOut != "" {
			t.Errorf("%s = %d %q %q", arg, code, out, errOut)
		}
	}
}

func TestHelpPrintsTheUsageOnStandardOutput(t *testing.T) {
	t.Parallel()
	for _, arg := range []string{"help", "--help", "-h"} {
		if code, out, errOut := run(t.Context(), t, nil, arg); code != 0 || !strings.HasPrefix(out, "usage: static-server") || errOut != "" {
			t.Errorf("%s = %d %q %q, want 0 and the usage on standard output", arg, code, out, errOut)
		}
	}
}

func TestCheckWarnsWhenTheStylesDoNotFit(t *testing.T) {
	t.Parallel()
	for name, styles := range map[string]int{"a small site": 2, "a site above the limit": csp.MaxPolicy / 50} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{"index.html": "<p>x</p>"}
			for i := range styles {
				files[fmt.Sprintf("page%d.html", i)] = fmt.Sprintf("<style>p%d{}</style>", i)
			}
			code, out, errOut := run(t.Context(), t, site(t, "", files), "check")
			if code != 0 || !strings.HasPrefix(out, "ok:") {
				t.Fatalf("check = %d %q %q", code, out, errOut)
			}
			if got, want := strings.Contains(errOut, "do not fit into the policy"), styles > 2; got != want {
				t.Errorf("warning %v, want %v: %q", got, want, errOut)
			}
		})
	}
}

func TestCheck(t *testing.T) {
	t.Parallel()
	const manifest = "variables:\n  api_url: {type: url, required: true}\n  docs_url: {type: url}\n"
	good := map[string]string{"index.html": `<a href="` + token.Value("docs_url") + `">d</a><script>x()</script>` + token.Base}
	code, out, errOut := run(t.Context(), t, site(t, manifest, good), "check")
	if code != 0 || !strings.Contains(out, "ok: mode site, 1 HTML documents, 1 files with placeholders") {
		t.Errorf("check = %d %q %q", code, out, errOut)
	}

	for name, tt := range map[string]struct {
		manifest string
		files    map[string]string
		extra    []string
		want     string
	}{
		"leftover placeholder": {manifest, map[string]string{"index.html": token.Value("undeclared")}, nil, "left after substitution"},
		"no index":             {manifest, map[string]string{"a.html": "x"}, nil, "index.html"},
		"bad manifest":         {"mode: nope\n", good, nil, "mode"},
		"unknown key":          {"moed: site\n", good, nil, "field moed"},
		"bad value":            {manifest, good, []string{"STATIC_SERVER_VAR_DOCS_URL=javascript:x"}, "VAR_DOCS_URL"},
		"undeclared variable":  {manifest, good, []string{"STATIC_SERVER_VAR_TYPO=x"}, "VAR_TYPO"},
		"inline CR":            {manifest, map[string]string{"index.html": "<script>a\r\nb</script>"}, nil, "carriage return"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			code, _, errOut := run(t.Context(), t, site(t, tt.manifest, tt.files, tt.extra...), "check")
			if code != 1 || !strings.Contains(errOut, tt.want) {
				t.Errorf("check = %d %q, want 1 with %q", code, errOut, tt.want)
			}
		})
	}
}

func TestAManifestThatIsNamedMustExist(t *testing.T) {
	t.Parallel()
	environ := []string{"STATIC_SERVER_DIR=" + t.TempDir(), "STATIC_SERVER_MANIFEST=/does/not/exist.yaml"}
	if code, _, errOut := run(t.Context(), t, environ, "check"); code != 1 || !strings.Contains(errOut, "manifest") {
		t.Errorf("check = %d %q", code, errOut)
	}
}

// freeAddr returns an address whose port was free a moment ago. A test that serves gets its
// address from serveOnFree, because another process can take the port before the server binds it.
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String()
}

func waitFor(t *testing.T, url string) *http.Response {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			return resp
		}
		if time.Now().After(deadline) {
			t.Fatalf("the server did not answer %s: %v", url, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestServeAndStop starts the server, calls it, its health check and its
// metrics port, stops it the way SIGTERM does and expects exit code 0.
func TestServeAndStop(t *testing.T) {
	t.Parallel()
	base := site(t, "robots: {noindex: true}\n", map[string]string{"index.html": "<p>hello</p>"})
	var environ []string
	r, addrs := serveOnFree(t, 2, func(addrs []string) *running {
		environ = append(slices.Clone(base), "STATIC_SERVER_LISTEN_ADDR="+addrs[0], "STATIC_SERVER_METRICS_LISTEN_ADDR="+addrs[1])
		return start(t, environ, "serve")
	})
	addr, metricsAddr := addrs[0], addrs[1]

	resp := waitFor(t, "http://"+addr+"/")
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || string(body) != "<p>hello</p>" || resp.Header.Get("X-Robots-Tag") == "" {
		t.Errorf("GET / = %d %q %v", resp.StatusCode, body, resp.Header)
	}
	if code, _, errOut := run(t.Context(), t, environ, "healthcheck"); code != 0 {
		t.Errorf("healthcheck = %d %q", code, errOut)
	}
	metrics := waitFor(t, "http://"+metricsAddr+"/metrics")
	text, _ := io.ReadAll(metrics.Body)
	_ = metrics.Body.Close()
	if !strings.Contains(string(text), "static_server_http_requests_total") {
		t.Errorf("the metrics port has no request counter")
	}

	r.stop()
	select {
	case <-r.done:
		if r.code != 0 {
			t.Errorf("exit code = %d, stderr %q", r.code, r.stderr.String())
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the server did not stop")
	}
	if !strings.Contains(r.stdout.String(), `"msg":"shutting down"`) {
		t.Errorf("the log has no shutdown line: %s", r.stdout.String())
	}
}

func TestMetricsAreOffByDefault(t *testing.T) {
	t.Parallel()
	base := site(t, "", map[string]string{"index.html": "x"})
	_, addrs := serveOnFree(t, 1, func(addrs []string) *running {
		return start(t, append(slices.Clone(base), "STATIC_SERVER_LISTEN_ADDR="+addrs[0]), "serve")
	})
	addr := addrs[0]
	first := waitFor(t, "http://"+addr+"/")
	_ = first.Body.Close()
	resp := waitFor(t, "http://"+addr+"/metrics")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("/metrics on the site port = %d, want 404", resp.StatusCode)
	}
}

func TestServeFailsOnBadSettings(t *testing.T) {
	t.Parallel()
	environ := site(t, "", map[string]string{"index.html": "x"}, "STATIC_SERVER_LISTEN_ADDR=nope")
	if code, _, errOut := run(t.Context(), t, environ, "serve"); code != 1 || !strings.Contains(errOut, "LISTEN_ADDR") {
		t.Errorf("serve = %d %q", code, errOut)
	}
}

func TestCheckCanRefuseSourceMaps(t *testing.T) {
	t.Parallel()
	for name, files := range map[string]map[string]string{
		"a map file":      {"index.html": "<p>x</p>", "assets/app.js.map": "{}"},
		"a comment":       {"index.html": "<p>x</p>", "assets/app.js": "a();\n//# sourceMappingURL=app.js.map"},
		"a style comment": {"index.html": "<p>x</p>", "a.css": "p{}\n/*# sourceMappingURL=a.css.map */"},
	} {
		environ := site(t, "", files)
		if code, _, errOut := run(t.Context(), t, environ, "check", "--deny-source-maps"); code != 1 || !strings.Contains(errOut, "source maps") {
			t.Errorf("%s: check --deny-source-maps = %d %q", name, code, errOut)
		}
		// Without the option the check passes.
		if code, _, errOut := run(t.Context(), t, environ, "check"); code != 0 {
			t.Errorf("%s: plain check = %d %q", name, code, errOut)
		}
	}
	environ := site(t, "", map[string]string{"index.html": "<p>x</p>", "app.js": "a();"})
	if code, _, errOut := run(t.Context(), t, environ, "check", "--deny-source-maps"); code != 0 {
		t.Errorf("a site without maps = %d %q", code, errOut)
	}
	if code, _, _ := run(t.Context(), t, environ, "serve", "--deny-source-maps"); code != 2 {
		t.Errorf("the option belongs to check only: exit code %d", code)
	}
}

func TestInvalidLanguageStart(t *testing.T) {
	t.Parallel()
	for _, cmd := range []string{"serve", "check"} {
		t.Run(cmd, func(t *testing.T) {
			t.Parallel()
			env := site(t, "", map[string]string{"index.html": "home"}, "STATIC_SERVER_LANGUAGE_STARTS=en=/", "STATIC_SERVER_DEFAULT_LANGUAGE=en")
			code, _, stderr := run(t.Context(), t, env, cmd)
			if code == 0 || !strings.Contains(stderr, "STATIC_SERVER_LANGUAGE_STARTS: expected a plain path") {
				t.Errorf("exit %d: %s", code, stderr)
			}
		})
	}
}
