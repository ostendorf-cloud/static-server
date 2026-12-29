// SPDX-License-Identifier: Apache-2.0

package settings_test

import (
	"log/slog"
	"net/netip"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/static-server/internal/manifest"
	"github.com/ostendorf-cloud/static-server/internal/settings"
)

const spaManifest = `
mode: spa
variables:
  api_url: {type: url, required: true}
  docs_url: {type: url}
  webapp_url: {type: url}
  owner: {type: text, default: Example Org}
derived:
  docs_sitemap: {of: docs_url, as: url, suffix: /sitemap_index.xml}
  webapp_path: {of: webapp_url, as: path}
runtime_config: {path: /config.json, variables: [api_url, docs_url]}
csp: {connect: ["${api_url}", "https://extra.example.com/"]}
robots: {noindex: true}
headers: {permissions-policy: "geolocation=()"}
well_known: [security.txt]
`

func load(t *testing.T, manifestText string, env map[string]string, opts settings.Options) (settings.Settings, error) {
	t.Helper()
	m, err := manifest.Parse(strings.NewReader(manifestText))
	if err != nil {
		t.Fatalf("manifest: %v", err)
	}
	full := map[string]string{}
	for k, v := range env {
		full[settings.Prefix+k] = v
	}
	return settings.Load(m, full, opts)
}

func TestLoadDefaults(t *testing.T) {
	t.Parallel()
	s, err := load(t, "", nil, settings.Options{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := map[string]string{"origin": "http://localhost:3000"}
	if s.SPA || s.ListenAddr != ":3000" || s.Dir != "/public" || s.MetricsAddr != "" || s.BasePath != "" ||
		s.LogLevel != slog.LevelInfo || s.NoIndex || s.BehindTLSProxy || s.TLSCertFile != "" {
		t.Errorf("unexpected defaults: %+v", s)
	}
	if diff := cmp.Diff(want, s.Values); diff != "" {
		t.Errorf("values (-want +got):\n%s", diff)
	}
}

func TestLoadMergesManifestAndEnvironment(t *testing.T) {
	t.Parallel()
	s, err := load(t, spaManifest, map[string]string{
		"PUBLIC_URL":     "https://example.com/app/",
		"VAR_API_URL":    "https://api.example.com/v1",
		"VAR_DOCS_URL":   "https://example.com/docs",
		"VAR_WEBAPP_URL": "https://example.com/app",
		"NOINDEX":        "false",
		"MODE":           "site",
	}, settings.Options{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if s.PublicOrigin != "https://example.com" || s.BasePath != "/app" {
		t.Errorf("public address = %q, %q", s.PublicOrigin, s.BasePath)
	}
	if s.SPA {
		t.Error("the environment did not win over the mode of the manifest")
	}
	if s.NoIndex {
		t.Error("the environment did not win over robots.noindex")
	}
	wantValues := map[string]string{
		"origin": "https://example.com", "api_url": "https://api.example.com/v1", "docs_url": "https://example.com/docs",
		"webapp_url": "https://example.com/app", "owner": "Example Org",
		"docs_sitemap": "https://example.com/docs/sitemap_index.xml", "webapp_path": "/app/",
	}
	if diff := cmp.Diff(wantValues, s.Values); diff != "" {
		t.Errorf("values (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff(map[string]string{"api_url": "https://api.example.com/v1", "docs_url": "https://example.com/docs"}, s.RuntimeConfig); diff != "" {
		t.Errorf("runtime config (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"https://api.example.com", "https://extra.example.com"}, s.CSP.Connect); diff != "" {
		t.Errorf("csp connect (-want +got):\n%s", diff)
	}
	if s.Headers["Permissions-Policy"] != "geolocation=()" || !s.WellKnown["security.txt"] {
		t.Errorf("headers = %v, well known = %v", s.Headers, s.WellKnown)
	}
}

func TestDerivedValuesAreEmptyOnAnotherHost(t *testing.T) {
	t.Parallel()
	s, err := load(t, spaManifest, map[string]string{
		"PUBLIC_URL": "https://example.com", "VAR_API_URL": "https://api.example.com",
		"VAR_DOCS_URL": "https://docs.example.com", "VAR_WEBAPP_URL": "https://app.example.com/x",
	}, settings.Options{})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if s.Values["docs_sitemap"] != "" || s.Values["webapp_path"] != "" {
		t.Errorf("derived values on another host = %q, %q, want none", s.Values["docs_sitemap"], s.Values["webapp_path"])
	}
}

func TestEnvironmentRefusals(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"required missing", nil, "STATIC_SERVER_VAR_API_URL: is required"},
		{"undeclared variable", map[string]string{"VAR_API_URL": "https://a.example.com", "VAR_TYPO": "x"}, "VAR_TYPO: the manifest declares no such variable"},
		{"bad url", map[string]string{"VAR_API_URL": "javascript:alert(1)"}, "VAR_API_URL"},
		{"bad text", map[string]string{"VAR_API_URL": "https://a.example.com", "VAR_OWNER": "<b>"}, "VAR_OWNER"},
		{"bad public url", map[string]string{"VAR_API_URL": "https://a.example.com", "PUBLIC_URL": "https://example.com/a?b"}, "PUBLIC_URL"},
		{"bad listen address", map[string]string{"VAR_API_URL": "https://a.example.com", "LISTEN_ADDR": "3000"}, "LISTEN_ADDR"},
		{"same metrics address", map[string]string{"VAR_API_URL": "https://a.example.com", "METRICS_LISTEN_ADDR": ":3000"}, "must differ"},
		{"bad mode", map[string]string{"VAR_API_URL": "https://a.example.com", "MODE": "proxy"}, "MODE"},
		{"bad boolean", map[string]string{"VAR_API_URL": "https://a.example.com", "BEHIND_TLS_PROXY": "yes"}, "BEHIND_TLS_PROXY"},
		{"certificate without key", map[string]string{"VAR_API_URL": "https://a.example.com", "TLS_CERT_FILE": "/c.pem"}, "together"},
		{"bad log level", map[string]string{"VAR_API_URL": "https://a.example.com", "LOG_LEVEL": "loud"}, "LOG_LEVEL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := load(t, spaManifest, tt.env, settings.Options{})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Load error = %v, want it to contain %q", err, tt.want)
			}
		})
	}
}

func TestOtherUnknownNamesAreIgnored(t *testing.T) {
	t.Parallel()
	// Kubernetes writes variables like these for a service called static-server.
	_, err := load(t, "", map[string]string{"PORT": "tcp://10.0.0.1:3000", "SERVICE_HOST": "10.0.0.1"}, settings.Options{})
	if err != nil {
		t.Errorf("Load: %v", err)
	}
}

func TestSampleFillsARequiredVariable(t *testing.T) {
	t.Parallel()
	s, err := load(t, spaManifest, nil, settings.Options{Sample: true})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if s.Values["api_url"] != "https://sample.example.com" {
		t.Errorf("api_url = %q", s.Values["api_url"])
	}
}

func TestAllMultipleErrorsAtOnce(t *testing.T) {
	t.Parallel()
	_, err := load(t, spaManifest, map[string]string{"LISTEN_ADDR": "x", "LOG_LEVEL": "loud"}, settings.Options{})
	if err == nil || !strings.Contains(err.Error(), "LISTEN_ADDR") || !strings.Contains(err.Error(), "LOG_LEVEL") ||
		!strings.Contains(err.Error(), "VAR_API_URL") {
		t.Errorf("Load error = %v, want every problem", err)
	}
}

func TestListenAddrAndManifestPath(t *testing.T) {
	t.Parallel()
	addr, useTLS, err := settings.ListenAddr(map[string]string{"STATIC_SERVER_LISTEN_ADDR": ":8443", "STATIC_SERVER_TLS_CERT_FILE": "/c"})
	if err != nil || addr != ":8443" || !useTLS {
		t.Errorf("ListenAddr = %q, %v, %v", addr, useTLS, err)
	}
	if p, explicit := settings.ManifestPath(nil); p != settings.DefaultManifestPath || explicit {
		t.Errorf("ManifestPath = %q, %v", p, explicit)
	}
	if p, explicit := settings.ManifestPath(map[string]string{"STATIC_SERVER_MANIFEST": "/m.yaml"}); p != "/m.yaml" || !explicit {
		t.Errorf("ManifestPath = %q, %v", p, explicit)
	}
}

func TestEnvironmentKeepsOnlyOurVariables(t *testing.T) {
	t.Parallel()
	got := settings.Environment([]string{"PATH=/bin", "STATIC_SERVER_DIR=/x", "STATIC_SERVER_VAR_A=b=c", "BROKEN"})
	want := map[string]string{"STATIC_SERVER_DIR": "/x", "STATIC_SERVER_VAR_A": "b=c"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Environment (-want +got):\n%s", diff)
	}
}

func TestMetricsAreBoundToLoopbackUnlessNamed(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		":9091": "127.0.0.1:9091", "9091": "127.0.0.1:9091", "0.0.0.0:9091": "0.0.0.0:9091", "10.1.2.3:9091": "10.1.2.3:9091",
	} {
		s, err := load(t, "", map[string]string{"METRICS_LISTEN_ADDR": in}, settings.Options{})
		if err != nil || s.MetricsAddr != want {
			t.Errorf("METRICS_LISTEN_ADDR=%q gives %q, %v; want %q", in, s.MetricsAddr, err, want)
		}
	}
	if _, err := load(t, "", map[string]string{"METRICS_LISTEN_ADDR": ":3000"}, settings.Options{}); err == nil {
		t.Error("the metrics port may share the port of the site on the loopback and the any address")
	}
	if _, err := load(t, "", map[string]string{"LISTEN_ADDR": "0.0.0.0:3000", "METRICS_LISTEN_ADDR": "127.0.0.1:3000"}, settings.Options{}); err == nil {
		t.Error("a metrics port on the same port as the any address was accepted")
	}
}

func TestHSTSAndLimitsHaveSafeDefaults(t *testing.T) {
	t.Parallel()
	s, err := load(t, "", nil, settings.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !s.HSTSIncludeSubdomains || s.MaxConnections != 1000 || s.ResponseFloor.Seconds() != 30 || s.MinRate != 32<<10 {
		t.Errorf("defaults: %+v", s)
	}
	s, err = load(t, "hsts: {include_subdomains: false}\nlimits: {max_connections: 5, response_timeout_floor: 7, min_rate: 100}\n", nil, settings.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if s.HSTSIncludeSubdomains || s.MaxConnections != 5 || s.ResponseFloor.Seconds() != 7 || s.MinRate != 100<<10 {
		t.Errorf("manifest values: %+v", s)
	}
}

func TestConnectionLimitsHaveSafeDefaults(t *testing.T) {
	t.Parallel()
	s, err := load(t, "", nil, settings.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if s.SlowRate != 256<<10 || s.SlowShare != 50 || s.MaxRequestsPerProxy != 1000 {
		t.Errorf("slow response defaults: %+v", s)
	}
	if s.MaxConnectionsPerClient != 100 || s.IdleTimeout.Seconds() != 10 || len(s.TrustedProxies) != 0 {
		t.Errorf("defaults: %+v", s)
	}
	s, err = load(t, "limits: {max_connections_per_client: 7, idle_timeout: 3, slow_rate: 64, slow_share: 25, max_requests_per_proxy: 9, trusted_proxies: ['10.0.0.0/8', '192.0.2.7']}\n", nil, settings.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if s.SlowRate != 64<<10 || s.SlowShare != 25 || s.MaxRequestsPerProxy != 9 {
		t.Errorf("slow response values: %+v", s)
	}
	if s.MaxConnectionsPerClient != 7 || s.IdleTimeout.Seconds() != 3 || len(s.TrustedProxies) != 2 ||
		!s.TrustedProxies[1].Contains(netip.MustParseAddr("192.0.2.7")) {
		t.Errorf("manifest values: %+v", s)
	}
}

func TestNoStorePrefixesAreCarriedOver(t *testing.T) {
	t.Parallel()
	s, err := load(t, "cache:\n  immutable: [assets/]\n  no_store: [vault/, assets/secret/]\n", nil, settings.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"vault/", "assets/secret/"}, s.NoStore); diff != "" {
		t.Errorf("NoStore (-want +got):\n%s", diff)
	}
}

func TestLanguageStarts(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, starts, def, reason string }{
		{"disabled", "", "", ""},
		{"blank", "  ", "  ", ""},
		{"trimmed", " en-US=/en-US/,DE=/German ", " EN-us ", ""},
		{"valid", "en-US=/en-US/,DE=/German", "EN-us", ""},
		{"missing default", "de=/de", "", "set together"},
		{"missing map", "", "de", "set together"},
		{"unknown default", "de=/de", "en", "must name a key"},
		{"invalid default", "de=/de", "*", "must name a key"},
		{"pair", "de", "de", "language=path"},
		{"empty", "de=/de,", "de", "language=path"},
		{"no path", "de=", "de", "language=path"},
		{"tag", "en_US=/en", "en", "invalid language tag"},
		{"duplicate variant", "de-1901-1901=/de", "de-1901-1901", "invalid language tag"},
		{"duplicate extension", "de-u-ca-gregory-U-nu-latn=/de", "de-u-ca-gregory-U-nu-latn", "invalid language tag"},
		{"wildcard", "*=/en", "en", "invalid language tag"},
		{"duplicate", "de=/de,DE=/other", "de", "duplicate language"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, err := load(t, "", map[string]string{"LANGUAGE_STARTS": tc.starts, "DEFAULT_LANGUAGE": tc.def}, settings.Options{})
			if tc.reason != "" {
				if err == nil || !strings.Contains(err.Error(), tc.reason) || !strings.Contains(err.Error(), "STATIC_SERVER_") {
					t.Fatalf("want %q, got %v", tc.reason, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			var want []settings.LanguageStart
			if strings.TrimSpace(tc.starts) != "" {
				want = []settings.LanguageStart{{Tag: "de", Path: "/German"}, {Tag: "en-us", Path: "/en-US/"}}
			}
			if diff := cmp.Diff(want, s.LanguageStarts); diff != "" {
				t.Error(diff)
			}
		})
	}
	for _, path := range []string{"/", "//host", "https://example.com", "relative", "/a/../b", "/./a", "/a//b", "/a//", "/a%20", "/a\\b", "/a\nb", "/a?q", "/a#x", "/a=b"} {
		t.Run(path, func(t *testing.T) {
			t.Parallel()
			_, err := load(t, "", map[string]string{"LANGUAGE_STARTS": "en=" + path, "DEFAULT_LANGUAGE": "en"}, settings.Options{})
			if err == nil || !strings.Contains(err.Error(), "STATIC_SERVER_LANGUAGE_STARTS: expected a plain path") {
				t.Errorf("path %q: %v", path, err)
			}
		})
	}
}

func TestDerivedURLKeepsQuery(t *testing.T) {
	t.Parallel()
	m := strings.Replace(spaManifest, "/sitemap_index.xml", "/sitemap.xml", 1)
	for source, want := range map[string]string{
		"https://example.com/docs?edition=stable":          "https://example.com/docs/sitemap.xml?edition=stable",
		"https://example.com/docs/?edition=stable+release": "https://example.com/docs/sitemap.xml?edition=stable+release",
	} {
		s, err := load(t, m, map[string]string{
			"PUBLIC_URL": "https://example.com", "VAR_API_URL": "https://api.example.com",
			"VAR_DOCS_URL": source,
		}, settings.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if s.Values["docs_url"] != source || s.Values["docs_sitemap"] != want {
			t.Errorf("source and sitemap = %q, %q, want %q, %q", s.Values["docs_url"], s.Values["docs_sitemap"], source, want)
		}
	}
}
