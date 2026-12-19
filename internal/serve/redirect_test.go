// SPDX-License-Identifier: Apache-2.0

package serve_test

import (
	"bufio"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/static-server/internal/serve"
)

var redirectHosts = []string{"example.com", "www.example.com:8443", "[2001:db8::1]", "192.0.2.1:8443"}

// redirect sends one request to the redirect listener. The Host header and the path are set as
// they are, so a test can send what a parser of a URL would refuse.
func redirect(t testing.TB, method, host, path, query string) *httptest.ResponseRecorder {
	t.Helper()
	h := serve.RedirectHandler(redirectHosts, slog.New(slog.DiscardHandler))
	req := httptest.NewRequestWithContext(t.Context(), method, "/", nil)
	req.Host = host
	req.URL.Path, req.URL.RawPath, req.URL.RawQuery = path, "", query
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestTheRedirectListenerSendsAnAllowedHostToHTTPS(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ host, path, query, want string }{
		{"example.com", "/", "", "https://example.com/"},
		{"example.com:80", "/docs/page.html", "a=1&b=%2F", "https://example.com/docs/page.html?a=1&b=%2F"},
		{"EXAMPLE.com", "/", "", "https://example.com/"},
		{"example.com.", "/", "", "https://example.com/"},
		{"example.com.:8080", "/", "", "https://example.com/"},
		{"www.example.com", "/a b", "", "https://www.example.com:8443/a%20b"},
		{"www.example.com:80", "/", "", "https://www.example.com:8443/"},
		{"[2001:db8::1]", "/", "", "https://[2001:db8::1]/"},
		{"[2001:DB8::1]:80", "/x", "", "https://[2001:db8::1]/x"},
		{"192.0.2.1", "/", "", "https://192.0.2.1:8443/"},
		// The path of a request never changes the host of the target.
		{"example.com", "//other.example/x", "", "https://example.com//other.example/x"},
		{"example.com", "/\\other.example", "", "https://example.com/%5Cother.example"},
		{"example.com", "/@other.example", "", "https://example.com/@other.example"},
		{"example.com", "@other.example", "", "https://example.com/@other.example"},
		{"example.com", "", "", "https://example.com/"},
		{"example.com", "/a\r\nSet-Cookie: x", "", "https://example.com/a%0D%0ASet-Cookie:%20x"},
	} {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			rec := redirect(t, method, tt.host, tt.path, tt.query)
			if got := rec.Header().Get("Location"); rec.Code != http.StatusMovedPermanently || got != tt.want {
				t.Errorf("%s with Host %q and path %q = %d to %q, want 301 to %q", method, tt.host, tt.path, rec.Code, got, tt.want)
			}
			if rec.Header().Get("Content-Security-Policy") == "" || rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("X-Request-ID") == "" {
				t.Errorf("the redirect for Host %q lacks a header: %v", tt.host, rec.Header())
			}
		}
	}
}

func TestTheRedirectListenerSendsNoOtherHostAnywhere(t *testing.T) {
	t.Parallel()
	for _, host := range []string{
		"", "other.example", "example.com.other.example", "other.example.com", "xexample.com", "example.comx",
		"other.example#example.com", "other.example?example.com", "other.example/example.com", "example.com/other.example",
		"example.com@other.example", "other.example@example.com", "example.com:80@other.example", "example.com:80:80",
		"example.com other.example", " example.com", "example.com ", "example.com,other.example", "example.com\tother.example",
		"example.com\x00", "example.com\x00.other.example", "example.com%00", "example.com..", ".example.com", "*.example.com",
		"example。com", "ｅxample.com", "xn--example-.com", "[example.com]", "[2001:db8::2]", "2001:db8::1", "[2001:db8::1",
		"192.0.2.2", "192.0.2.1.", "0xc0.0.2.1", "3221225985", "localhost", "127.0.0.1", "example.com:", ":80", ":", "[]", "[]:80",
		strings.Repeat("a", 70000) + ".example.com",
	} {
		for _, path := range []string{"/", "//example.com/", "/https://example.com/"} {
			rec := redirect(t, http.MethodGet, host, path, "next=https://example.com")
			if rec.Code != http.StatusMisdirectedRequest || rec.Header().Get("Location") != "" {
				t.Errorf("Host %.60q with path %q = %d to %q, want 421 and no target", host, path, rec.Code, rec.Header().Get("Location"))
			}
			if rec.Header().Get("Content-Security-Policy") == "" || rec.Header().Get("Cache-Control") != "no-store" {
				t.Errorf("the answer for Host %.60q lacks a header: %v", host, rec.Header())
			}
		}
	}
}

// TestTheRedirectTargetKeepsTheHostForParsedRequests sends request lines through the parser of
// the standard library, so a path arrives as a server sees it, and reads the target back as a
// client does.
func TestTheRedirectTargetKeepsTheHostForParsedRequests(t *testing.T) {
	t.Parallel()
	for _, target := range []string{
		"//evil.example/", "/\\evil.example/", "/%2f/evil.example", "/%5cevil.example", "/a\\b",
		"///evil.example", "http://example.com//evil.example/", "http://example.com/\\evil.example",
		"http://other.example/x", "*",
	} {
		req, err := http.ReadRequest(bufio.NewReader(strings.NewReader("GET " + target + " HTTP/1.1\r\nHost: example.com\r\n\r\n")))
		if err != nil {
			continue
		}
		rec := httptest.NewRecorder()
		serve.RedirectHandler(redirectHosts, slog.New(slog.DiscardHandler)).ServeHTTP(rec, req)
		if rec.Code == http.StatusMisdirectedRequest {
			continue
		}
		location := rec.Header().Get("Location")
		u, err := url.Parse(location)
		if err != nil || u.Scheme != "https" || u.Host != "example.com" || !strings.HasPrefix(location, "https://example.com/") {
			t.Errorf("request target %q gives the Location %q (%v), want a path on https://example.com", target, location, err)
		}
	}
}

func TestTheRedirectListenerTakesOnlyGetAndHead(t *testing.T) {
	t.Parallel()
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodOptions, http.MethodConnect, http.MethodTrace, "PROPFIND"} {
		rec := redirect(t, method, "example.com", "/", "")
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" || rec.Header().Get("Location") != "" {
			t.Errorf("%s = %d, Allow %q, Location %q", method, rec.Code, rec.Header().Get("Allow"), rec.Header().Get("Location"))
		}
		if rec.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("the answer to %s lacks the policy", method)
		}
	}
}

// FuzzRedirect sends any Host header, path and query to the redirect listener. It answers with a
// redirect or with 421. The target of a redirect is an https address whose host is an entry of
// the list, whatever the request says.
func FuzzRedirect(f *testing.F) {
	f.Add("example.com", "/", "")
	f.Add("example.com:80", "//other.example/", "a=b")
	f.Add("other.example", "/", "")
	f.Add("example.com@other.example", "/@other.example", "")
	f.Add("www.example.com.", "/\\other.example", "x=\r\n")
	f.Add("[2001:db8::1]:80", "https://other.example", "")
	f.Add("EXAMPLE.COM", "", "#")
	f.Fuzz(func(t *testing.T, host, path, query string) {
		rec := redirect(t, http.MethodGet, host, path, query)
		location := rec.Header().Get("Location")
		switch rec.Code {
		case http.StatusMisdirectedRequest:
			if location != "" {
				t.Fatalf("Host %q: 421 with the target %q", host, location)
			}
		case http.StatusMovedPermanently:
			u, err := url.Parse(location)
			if err != nil {
				t.Fatalf("Host %q, path %q: the target %q is no address: %v", host, path, location, err)
			}
			if u.Scheme != "https" || u.User != nil || !slices.Contains(redirectHosts, u.Host) {
				t.Fatalf("Host %q, path %q: the target %q is not on a host of the list", host, path, location)
			}
			if strings.ContainsAny(location, "\r\n\x00 ") {
				t.Fatalf("Host %q, path %q: the target %q holds a character that ends a header", host, path, location)
			}
		default:
			t.Fatalf("Host %q, path %q = %d", host, path, rec.Code)
		}
	})
}
