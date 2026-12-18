// SPDX-License-Identifier: Apache-2.0

package health_test

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ostendorf-cloud/static-server/internal/health"
)

func TestCheck(t *testing.T) {
	t.Parallel()
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(ok.Close)
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "no", http.StatusServiceUnavailable)
	}))
	t.Cleanup(failing.Close)
	secure := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(secure.Close)

	addr := func(s *httptest.Server) string { return s.Listener.Addr().String() }
	if err := health.Check(t.Context(), addr(ok), false); err != nil {
		t.Errorf("a healthy server: %v", err)
	}
	if err := health.Check(t.Context(), addr(failing), false); err == nil {
		t.Error("a failing server counts as healthy")
	}
	if err := health.Check(t.Context(), addr(secure), true); err != nil {
		t.Errorf("a healthy TLS server: %v", err)
	}
	if err := health.Check(t.Context(), addr(secure), false); err == nil {
		t.Error("plain HTTP to a TLS server counts as healthy")
	}
	// Only the loopback is ever called: another host in the address is replaced.
	_, port, _ := net.SplitHostPort(addr(ok))
	for _, host := range []string{"no-such-host.invalid", "10.255.255.1", "example.com", "0.0.0.0", ""} {
		if err := health.Check(t.Context(), net.JoinHostPort(host, port), false); err != nil {
			t.Errorf("host %q: %v", host, err)
		}
	}
	if err := health.Check(t.Context(), "not an address", false); err == nil {
		t.Error("a bad address counts as healthy")
	}
}
