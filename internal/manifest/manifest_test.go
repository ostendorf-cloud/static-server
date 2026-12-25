// SPDX-License-Identifier: Apache-2.0

package manifest_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/static-server/internal/manifest"
	"github.com/ostendorf-cloud/static-server/internal/value"
)

const full = `
mode: spa
variables:
  api_url: {type: url, required: true}
  docs_url: {type: url}
  owner: {type: text, default: Example Org}
  area: {type: path, default: /app}
derived:
  docs_sitemap: {of: docs_url, as: url, suffix: /sitemap.xml}
origin_with_base: [llms.txt]
runtime_config:
  path: /config.json
  variables: [api_url]
csp:
  connect: ["${api_url}", "https://api.example.com"]
  img: [data:]
  wasm: true
  style_attributes: true
robots: {noindex: true}
headers:
  Permissions-Policy: geolocation=()
well_known: [security.txt]
cache:
  immutable: [assets/, _nuxt/]
  revalidate: [assets/builds/]
  no_store: [vault/]
`

func TestParseFull(t *testing.T) {
	t.Parallel()
	m, err := manifest.Parse(strings.NewReader(full))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if m.Mode != manifest.ModeSPA || !m.Robots.NoIndex || m.Variables["api_url"].Type != value.URL ||
		m.RuntimeConfig.Path != "/config.json" || m.Derived["docs_sitemap"].As != manifest.AsURL {
		t.Errorf("unexpected manifest: %+v", m)
	}
}

func TestEmptyManifestIsASite(t *testing.T) {
	t.Parallel()
	for _, in := range []string{"", "# only a comment\n"} {
		m, err := manifest.Parse(strings.NewReader(in))
		if err != nil {
			t.Fatalf("Parse(%q): %v", in, err)
		}
		if diff := cmp.Diff(manifest.ModeSite, m.Mode); diff != "" {
			t.Errorf("mode: %s", diff)
		}
	}
}

func TestParseRefuses(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, in, want string }{
		{"unknown key", "moed: site\n", "field moed not found"},
		{"unknown nested key", "variables:\n  a: {type: text, dflt: x}\n", "field dflt not found"},
		{"second document", "mode: site\n---\nmode: spa\n", "more than one document"},
		{"duplicate key", "mode: site\nmode: spa\n", "already defined"},
		{"wrong type", "variables: [a]\n", "cannot unmarshal"},
		{"bad mode", "mode: proxy\n", "mode: must be"},
		{"bad type", "variables:\n  a: {type: int}\n", "type: must be url, path or text"},
		{"reserved name", "variables:\n  origin: {type: url}\n", "not be origin or base"},
		{"upper case name", "variables:\n  Docs: {type: url}\n", "lower case"},
		{"bad default", "variables:\n  a: {type: url, default: 'javascript:x'}\n", "default"},
		{"required with default", "variables:\n  a: {type: text, required: true, default: x}\n", "no default"},
		{"derived of a text", "variables:\n  a: {type: text}\nderived:\n  b: {of: a, as: url}\n", "type url"},
		{"derived form", "variables:\n  a: {type: url}\nderived:\n  b: {of: a, as: file}\n", "path or url"},
		{"runtime config of an unknown variable", "runtime_config: {path: /c.json, variables: [x]}\n", "not a declared variable"},
		{"runtime config path", "variables:\n  a: {type: text}\nruntime_config: {path: /c.js, variables: [a]}\n", ".json"},
		{"csp source", "csp:\n  connect: ['*']\n", "must be an origin"},
		{"csp reference", "csp:\n  connect: ['${x}']\n", "variable of type url"},
		{"protected header", "headers:\n  Content-Security-Policy: default-src *\n", "owns this header"},
		{"robots header", "headers:\n  X-Robots-Tag: all\n", "owns this header"},
		{"header with newline", "headers:\n  X-A: \"a\\nb\"\n", "printable ASCII"},
		{"well known path", "well_known: [../x]\n", "plain lower case name"},
		{"cache prefix", "cache:\n  immutable: ['/a']\n", "path prefix"},
		{"no_store bad prefix", "cache:\n  no_store: [/a]\n", "must be a path prefix"},
		{"no_store without a slash", "cache:\n  no_store: [a]\n", "must be a path prefix"},
		{"revalidate outside", "cache:\n  revalidate: [a/]\n", "not inside"},
		{"origin with base path", "origin_with_base: [a/b.txt]\n", "root of the site"},
		{"scheme-wide wildcard", "csp:\n  connect: ['https://*']\n", "never allowed"},
		{"scheme only", "csp:\n  img: ['https:']\n", "must be an origin"},
		{"wildcard host without the opt-in", "csp:\n  connect: ['https://*.example.com']\n", "allow_wildcard_hosts"},
		{"wildcard host with a bare suffix", "csp:\n  allow_wildcard_hosts: true\n  connect: ['https://*.com']\n", "must be an origin"},
		{"port out of range", "csp:\n  connect: ['https://api.example.com:99999']\n", "must be an origin"},
		{"refresh header", "headers:\n  Refresh: '0; url=https://evil.example.com'\n", "owns this header"},
		{"location header", "headers:\n  Location: https://example.com\n", "owns this header"},
		{"wildcard cors origin", "headers:\n  Access-Control-Allow-Origin: '*'\n", "one origin"},
		{"two cors origins", "headers:\n  Access-Control-Allow-Origin: 'https://a.example.com https://b.example.com'\n", "one origin"},
		{"cors origin with a path", "headers:\n  Access-Control-Allow-Origin: 'https://a.example.com/x'\n", "one origin"},
		{"quoted yes", "variables:\n  a: {type: text, required: \"yes\"}\n", "true or false"},
		{"plain yes", "csp:\n  wasm: yes\n", "true or false"},
		{"number as boolean", "robots:\n  noindex: 1\n", "true or false"},
		{"capital true", "csp:\n  wasm: True\n", "true or false"},
		{"limit too high", "limits:\n  max_connections: 1000000\n", "max_connections"},
		{"limit floor too low", "limits:\n  response_timeout_floor: 1\n", "response_timeout_floor"},
		{"limit rate negative", "limits:\n  min_rate: -1\n", "min_rate"},
		{"slow rate negative", "limits:\n  slow_rate: -5\n", "slow_rate"},
		{"slow share over 100", "limits:\n  slow_share: 101\n", "slow_share"},
		{"slow share negative", "limits:\n  slow_share: -1\n", "slow_share"},
		{"proxy limit too high", "limits:\n  max_requests_per_proxy: 5000000\n", "max_requests_per_proxy"},
		{"idle timeout too long", "limits:\n  idle_timeout: 1000\n", "idle_timeout"},
		{"idle timeout negative", "limits:\n  idle_timeout: -3\n", "idle_timeout"},
		{"per client limit negative", "limits:\n  max_connections_per_client: -1\n", "max_connections_per_client"},
		{"trusted proxy that is no address", "limits:\n  trusted_proxies: [proxy.example.com]\n", "trusted_proxies"},
		{"trusted proxy with a bad network", "limits:\n  trusted_proxies: ['10.0.0.0/40']\n", "trusted_proxies"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := manifest.Parse(strings.NewReader(tt.in))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Parse error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestParseRefusesALargeManifest(t *testing.T) {
	t.Parallel()
	in := "# " + strings.Repeat("a", manifest.MaxBytes) + "\n"
	if _, err := manifest.Parse(strings.NewReader(in)); err == nil {
		t.Error("Parse accepted a manifest over the size limit")
	}
}

func TestSourceReference(t *testing.T) {
	t.Parallel()
	if got := manifest.SourceReference("${api_url}"); got != "api_url" {
		t.Errorf("SourceReference = %q", got)
	}
	if got := manifest.SourceReference("https://example.com"); got != "" {
		t.Errorf("SourceReference = %q, want none", got)
	}
}

func TestAllowedSources(t *testing.T) {
	t.Parallel()
	in := "csp:\n  allow_wildcard_hosts: true\n  connect: ['https://*.example.com', 'https://api.example.com:8443']\nheaders:\n  Access-Control-Allow-Origin: https://app.example.com\n"
	if _, err := manifest.Parse(strings.NewReader(in)); err != nil {
		t.Errorf("Parse: %v", err)
	}
}

func TestTrustedProxiesTakeAddressesAndNetworks(t *testing.T) {
	t.Parallel()
	in := "limits:\n  trusted_proxies: ['10.0.0.0/8', '192.0.2.7', '2001:db8::/32']\n"
	if _, err := manifest.Parse(strings.NewReader(in)); err != nil {
		t.Errorf("Parse: %v", err)
	}
}

func TestNoStoreMayOverlapImmutable(t *testing.T) {
	t.Parallel()
	m, err := manifest.Parse(strings.NewReader("cache:\n  immutable: [assets/]\n  no_store: [assets/]\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(m.Cache.NoStore) != 1 || m.Cache.NoStore[0] != "assets/" {
		t.Errorf("NoStore = %v", m.Cache.NoStore)
	}
}

func TestTheNumbersOfTheLimitsAreWholeNumbersInTheirRange(t *testing.T) {
	t.Parallel()
	for _, key := range []string{
		"max_connections", "response_timeout_floor", "min_rate", "max_connections_per_client",
		"max_requests_per_proxy", "slow_rate", "slow_share", "idle_timeout",
	} {
		t.Run(key, func(t *testing.T) {
			t.Parallel()
			for _, v := range []string{"0", "null", "~", "", "1.8", "50.0", "1e1", "'50'", "true", "-1", "99999999999999999999"} {
				_, err := manifest.Parse(strings.NewReader("limits:\n  " + key + ": " + v + "\n"))
				if err == nil || !strings.Contains(err.Error(), "must be a whole number") {
					t.Errorf("%s: %q = %v, want an error", key, v, err)
				}
			}
			if _, err := manifest.Parse(strings.NewReader("limits:\n  " + key + ": 50\n")); err != nil {
				t.Errorf("%s: 50 = %v", key, err)
			}
		})
	}
}

func TestLimitsWithoutANumberAreFine(t *testing.T) {
	t.Parallel()
	for _, in := range []string{"limits:\n", "limits: {}\n", "limits:\n  trusted_proxies: null\n", "limits:\n  trusted_proxies: []\n"} {
		if _, err := manifest.Parse(strings.NewReader(in)); err != nil {
			t.Errorf("Parse(%q) = %v", in, err)
		}
	}
	if _, err := manifest.Parse(strings.NewReader("limits:\n  slow: 1\n")); err == nil || !strings.Contains(err.Error(), "field slow not found") {
		t.Errorf("an unknown key below limits = %v", err)
	}
}
