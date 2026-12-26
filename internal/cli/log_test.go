// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/static-server/internal/cli"
)

// serveWithLog runs serve on a free address, with or without a terminal, and returns the address.
func serveWithLog(t *testing.T, terminal bool, extra []string, args ...string) (r *running, addr string) {
	t.Helper()
	environ := append(site(t, "", map[string]string{"index.html": "<p>home</p>"}), extra...)
	r, addrs := serveOnFree(t, 1, func(addrs []string) *running {
		return startOn(t, terminal, environ, append([]string{"serve", "--listen", addrs[0]}, args...)...)
	})
	return r, addrs[0]
}

func TestTheLogFormatFollowsTheOutput(t *testing.T) {
	t.Parallel()
	const text, json = `level=INFO msg=starting version=1`, `"level":"INFO","msg":"starting","version":"1"`
	for name, tt := range map[string]struct {
		terminal bool
		extra    []string
		args     []string
		want     string
	}{
		"a pipe":                          {false, nil, nil, json},
		"a terminal":                      {true, nil, nil, text},
		"a terminal with the variable":    {true, []string{"STATIC_SERVER_LOG_FORMAT=json"}, nil, json},
		"a pipe with the variable":        {false, []string{"STATIC_SERVER_LOG_FORMAT= TEXT "}, nil, text},
		"a pipe with the flag":            {false, nil, []string{"--log-format", "text"}, text},
		"the flag wins over the variable": {true, []string{"STATIC_SERVER_LOG_FORMAT=text"}, []string{"--log-format=json"}, json},
		"an empty variable":               {true, []string{"STATIC_SERVER_LOG_FORMAT="}, nil, text},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, addr := serveWithLog(t, tt.terminal, tt.extra, tt.args...)
			resp := waitFor(t, "http://"+addr+"/")
			_ = resp.Body.Close()
			if !strings.Contains(r.stdout.String(), tt.want) {
				t.Errorf("the log has no %q:\n%s", tt.want, r.stdout.String())
			}
		})
	}
}

// TestTheLoadedSiteIsNamed expects the size of the site between the two lines of the start. The
// precompressed copy counts, the hidden file is not read.
func TestTheLoadedSiteIsNamed(t *testing.T) {
	t.Parallel()
	const page = "<p>home</p>"
	var packed bytes.Buffer
	w := gzip.NewWriter(&packed)
	_, _ = w.Write([]byte(page))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	environ := site(t, "", map[string]string{"index.html": page, "index.html.gz": packed.String(), ".env": "hidden"})
	r, addrs := serveOnFree(t, 1, func(addrs []string) *running {
		return start(t, environ, "serve", "--listen", addrs[0])
	})
	resp := waitFor(t, "http://"+addrs[0]+"/")
	_ = resp.Body.Close()
	log := r.stdout.String()
	loaded := fmt.Sprintf(`"msg":"site loaded","files":2,"bytes":%d}`, len(page)+packed.Len())
	starting, at, listening := strings.Index(log, `"msg":"starting"`), strings.Index(log, loaded), strings.Index(log, `"msg":"listening"`)
	if starting < 0 || at < starting || listening < at {
		t.Errorf("the log has no %s between starting and listening:\n%s", loaded, log)
	}
}

func TestALogFormatThatIsNoneStopsTheStart(t *testing.T) {
	t.Parallel()
	environ := site(t, "", map[string]string{"index.html": "x"})
	for _, value := range []string{"xml", "json,text", "text\x1b[2J", "auto"} {
		for _, terminal := range []bool{false, true} {
			var out, errOut bytes.Buffer
			code := cli.Run(t.Context(), []string{"serve", "--log-format", value}, cli.Process{
				Environ: environ, Stdout: &out, Stderr: &errOut, Terminal: terminal,
			})
			if code != 1 || !strings.Contains(errOut.String(), "STATIC_SERVER_LOG_FORMAT: must be json or text") {
				t.Errorf("serve --log-format %q = %d %q", value, code, errOut.String())
			}
			if strings.Contains(errOut.String(), "\x1b") {
				t.Errorf("the error for %q writes a control character to the terminal: %q", value, errOut.String())
			}
		}
	}
}

// TestTheTextLogKeepsARequestOnItsLine sends paths and request IDs that try to start a line of
// their own or to move the cursor of a terminal. Each request stays one line of plain text.
func TestTheTextLogKeepsARequestOnItsLine(t *testing.T) {
	t.Parallel()
	r, addr := serveWithLog(t, true, nil)
	first := waitFor(t, "http://"+addr+"/")
	_ = first.Body.Close()
	deadline := time.Now().Add(10 * time.Second)
	requests := func(want int) {
		t.Helper()
		for strings.Count(r.stdout.String(), "msg=request") < want {
			if time.Now().After(deadline) {
				t.Fatalf("the log has not %d requests:\n%s", want, r.stdout.String())
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	requests(1)
	before := strings.Count(r.stdout.String(), "\n")
	paths := []string{
		"/a%0Alevel=ERROR%20msg=forged",
		"/a%0D%0Atime=2026-01-01%20level=ERROR%20msg=forged",
		"/%1B%5B2J%1B%5B31mred",
		"/a%20b=%22c%22",
		"/%E2%80%A8line",
		"/%00null",
		"/%07bell%08",
	}
	for i, path := range paths {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		requests(i + 2)
	}
	log := r.stdout.String()
	if got := strings.Count(log, "\n") - before; got != len(paths) {
		t.Errorf("%d requests wrote %d lines:\n%s", len(paths), got, log)
	}
	if errOut := r.stderr.String(); errOut != "" {
		t.Errorf("the server wrote to standard error: %q", errOut)
	}
	for _, c := range log {
		if c != '\n' && (c < 0x20 || c == 0x7f || c == 0x2028) {
			t.Errorf("the log holds the control character %U:\n%q", c, log)
			break
		}
	}
	written := regexp.MustCompile(`^time=\S+ level=INFO msg=(starting|"site loaded"|listening|request) `)
	for line := range strings.SplitSeq(strings.TrimSpace(log), "\n") {
		if !written.MatchString(line) {
			t.Errorf("a line that the server did not write this way: %q", line)
		}
	}
}
