// SPDX-License-Identifier: Apache-2.0

package serve

import (
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

// maxHost is the longest name of a host.
const maxHost = 253

// HostOf returns the name in a Host header or in an entry of the allowed hosts: without its
// port, in lower case, and a name without the dot at its end. An IPv6 address keeps its
// brackets. It reports false for a text that is no host with an optional port, so a header that
// only looks like an allowed host selects nothing.
func HostOf(hostport string) (string, bool) {
	host, port := hostport, ""
	if strings.HasPrefix(hostport, "[") {
		end := strings.IndexByte(hostport, ']')
		if end < 0 {
			return "", false
		}
		host, port = hostport[:end+1], hostport[end+1:]
		if addr, err := netip.ParseAddr(host[1:end]); err != nil || !addr.Is6() || addr.Zone() != "" {
			return "", false
		}
	} else if i := strings.IndexByte(hostport, ':'); i >= 0 {
		host, port = hostport[:i], hostport[i:]
	}
	if port != "" {
		digits := strings.TrimPrefix(port, ":")
		if digits == port || digits == "" || len(digits) > 5 || strings.Trim(digits, "0123456789") != "" {
			return "", false
		}
	}
	host = strings.ToLower(host)
	if _, err := netip.ParseAddr(host); err != nil && !strings.HasPrefix(host, "[") {
		// A name may end in a dot. An address may not.
		name := strings.TrimSuffix(host, ".")
		if _, err := netip.ParseAddr(name); err == nil {
			return "", false
		}
		host = name
	}
	if host == "" || len(host) > maxHost {
		return "", false
	}
	for _, c := range []byte(host) {
		letter := c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
		if !letter && c != '.' && c != '-' && c != '_' && c != ':' && c != '[' && c != ']' {
			return "", false
		}
	}
	return host, true
}

// RedirectHandler is the plain HTTP listener of a server that speaks TLS: it answers a GET or
// HEAD request with a redirect to the same path on HTTPS and serves nothing else.
//
// The host of the target is always an entry of hosts, which the operator wrote. The Host header
// of the request only selects the entry. A request for any other host gets no redirect, so the
// listener cannot be made to send a visitor to a host that the operator did not name. An entry
// is a host, or a host and the port of the HTTPS listener.
func RedirectHandler(hosts []string, logger *slog.Logger) http.Handler {
	targets := make(map[string]string, len(hosts))
	for _, entry := range hosts {
		if name, ok := HostOf(entry); ok {
			targets[name] = entry
		}
	}
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := w.Header()
		header.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		header.Set("X-Content-Type-Options", "nosniff")
		header.Set("Referrer-Policy", "no-referrer")
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			header.Set("Allow", "GET, HEAD")
			header.Set("Cache-Control", "no-store")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name, ok := HostOf(r.Host)
		target, known := targets[name]
		if !ok || !known {
			header.Set("Cache-Control", "no-store")
			http.Error(w, "misdirected request", http.StatusMisdirectedRequest)
			return
		}
		// The target is the scheme and a host of the list, then the path of the request after
		// exactly one slash that this code writes. The path never forms the start of the
		// target, so a path with more slashes or a backslash stays a path on that host.
		location := url.URL{
			Scheme: "https", Host: target, Path: "/" + strings.TrimPrefix(r.URL.Path, "/"),
			RawQuery: strings.TrimPrefix(redirectQuery(r), "?"),
		}
		if raw := r.URL.RawPath; raw != "" {
			location.RawPath = "/" + strings.TrimPrefix(raw, "/")
		}
		// The host is an entry of the list of the operator, so the target is one of them.
		http.Redirect(w, r, location.String(), http.StatusMovedPermanently) //nolint:gosec // Not an open redirect.
	})
	return observe(h, logger.With("listener", "redirect"), nil, "", Options{})
}
