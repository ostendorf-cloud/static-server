// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// hold requests a file as the client with the forwarded address, reads the status line and then
// stops, so the request keeps running until the connection is closed.
func hold(t *testing.T, addr, path, forwarded string) net.Conn {
	t.Helper()
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, "GET "+path+" HTTP/1.1\r\nHost: x\r\nX-Forwarded-For: "+forwarded+"\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || !strings.Contains(line, " 200 ") {
		t.Fatalf("GET %s = %q %v, want 200", path, line, err)
	}
	return conn
}

// The refusal of a client behind a trusted proxy is an answer like any other: it has the security
// headers, a request ID, a log line and a metric. A reload keeps the count of the running requests.
func TestARefusedProxyClientIsVisible(t *testing.T) {
	t.Parallel()
	const client = "192.0.2.1"
	for name, watch := range map[string]bool{"without watch mode": false, "with watch mode": true} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := folder(t, map[string]string{
				"index.html":         "<p>one</p>",
				"big.bin":            strings.Repeat("x", 32<<20),
				"static-server.yaml": "limits:\n  trusted_proxies: [127.0.0.1]\n  max_connections_per_client: 1\n",
			})
			r, addrs := serveOnFree(t, 2, func(addrs []string) *running {
				args := []string{"serve", "--listen", addrs[0], dir}
				if watch {
					args = slices.Insert(args, 1, "--watch")
				}
				return start(t, []string{"STATIC_SERVER_METRICS_LISTEN_ADDR=" + addrs[1]}, args...)
			})
			base := "http://" + addrs[0]
			forwarded := map[string]string{"X-Forwarded-For": client}
			eventually(t, base+"/", "<p>one</p>")
			held := hold(t, addrs[0], "/big.bin", client)

			code, _, header := page(t, base+"/", forwarded)
			if code != http.StatusServiceUnavailable {
				t.Fatalf("a second request = %d, want 503", code)
			}
			for _, key := range []string{"Retry-After", "Content-Security-Policy", "X-Request-ID"} {
				if header.Get(key) == "" {
					t.Errorf("the 503 has no %s", key)
				}
			}
			id := header.Get("X-Request-ID")
			deadline := time.Now().Add(5 * time.Second)
			for id != "" && !strings.Contains(r.stdout.String(), `"request_id":"`+id+`"`) && time.Now().Before(deadline) {
				time.Sleep(20 * time.Millisecond)
			}
			if id == "" || !strings.Contains(r.stdout.String(), `"request_id":"`+id+`"`) {
				t.Error("the log has no line of the 503")
			}
			if _, text := status(t, "http://"+addrs[1]+"/metrics"); !strings.Contains(text, `static_server_http_requests_total{kind="index",status="503"} 1`) {
				t.Errorf("the metrics do not count the 503:\n%s", text)
			}

			if watch {
				if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<p>two, a longer page</p>"), 0o600); err != nil {
					t.Fatal(err)
				}
				eventually(t, base+"/", "<p>two, a longer page</p>")
				if code, _, _ := page(t, base+"/", forwarded); code != http.StatusServiceUnavailable {
					t.Errorf("after a reload a second request = %d, want 503", code)
				}
			}

			_ = held.Close()
			deadline = time.Now().Add(10 * time.Second)
			for {
				code, _, _ := page(t, base+"/", forwarded)
				if code == http.StatusOK {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("after the held request ended = %d, want 200", code)
				}
				time.Sleep(50 * time.Millisecond)
			}
		})
	}
}
