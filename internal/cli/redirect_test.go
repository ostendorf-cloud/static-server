// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// ask sends a request with a Host header of its own and does not follow a redirect.
func ask(t *testing.T, addr, host, path string) (code int, location string) {
	t.Helper()
	// One connection per request: a connection that waits unused would delay the stop of the server.
	client := &http.Client{
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Host = host
		resp, err := client.Do(req)
		if err == nil {
			_ = resp.Body.Close()
			return resp.StatusCode, resp.Header.Get("Location")
		}
		if time.Now().After(deadline) {
			t.Fatalf("the redirect listener did not answer: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestServeWithARedirectListener(t *testing.T) {
	t.Parallel()
	certFile, keyFile := certificate(t, t.TempDir())
	dir := folder(t, map[string]string{"index.html": "<p>home</p>"})
	var port string
	r, addrs := serveOnFree(t, 2, func(addrs []string) *running {
		_, port, _ = net.SplitHostPort(addrs[0])
		return start(t, nil, "serve", "--listen", addrs[0], "--tls-cert", certFile, "--tls-key", keyFile,
			"--redirect-listen", addrs[1], "--redirect-hosts", "example.com:"+port+",www.example.com", dir)
	})
	plain := addrs[1]

	for _, tt := range []struct {
		host, path string
		code       int
		location   string
	}{
		{"example.com", "/docs/?a=1", http.StatusMovedPermanently, "https://example.com:" + port + "/docs/?a=1"},
		{"www.example.com:80", "/", http.StatusMovedPermanently, "https://www.example.com/"},
		{"other.example", "/", http.StatusMisdirectedRequest, ""},
		{"example.com.other.example", "//example.com/", http.StatusMisdirectedRequest, ""},
		{plain, "/", http.StatusMisdirectedRequest, ""},
	} {
		if code, location := ask(t, plain, tt.host, tt.path); code != tt.code || location != tt.location {
			t.Errorf("Host %q, GET %s = %d to %q, want %d to %q", tt.host, tt.path, code, location, tt.code, tt.location)
		}
	}
	// The listener serves no file and no health endpoint.
	for _, path := range []string{"/index.html", "/healthz"} {
		if code, _ := ask(t, plain, "other.example", path); code != http.StatusMisdirectedRequest {
			t.Errorf("GET %s on the redirect listener = %d, want 421", path, code)
		}
	}
	if !strings.Contains(r.stdout.String(), `"listener":"redirect"`) {
		t.Errorf("the log has no line of the redirect listener:\n%s", r.stdout.String())
	}
}

func TestTheRedirectListenerNeedsTLSAndHosts(t *testing.T) {
	t.Parallel()
	dir := folder(t, map[string]string{"index.html": "<p>home</p>"})
	for name, tt := range map[string]struct {
		args []string
		want string
	}{
		"without TLS":                       {[]string{"--redirect-listen", "127.0.0.1:8081", "--redirect-hosts", "example.com"}, "needs TLS_CERT_FILE"},
		"without hosts":                     {[]string{"--redirect-listen", "127.0.0.1:8081"}, "REDIRECT_HOSTS"},
		"hosts alone":                       {[]string{"--redirect-hosts", "example.com"}, "needs REDIRECT_LISTEN_ADDR"},
		"socket activation without systemd": {[]string{"--socket-activation"}, "socket activation"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			code, _, errOut := run(t.Context(), t, nil, append(append([]string{"serve", "--listen", freeAddr(t)}, tt.args...), dir)...)
			if code != 1 || !strings.Contains(errOut, tt.want) {
				t.Errorf("serve %v = %d %q, want 1 with %q", tt.args, code, errOut, tt.want)
			}
		})
	}
}
