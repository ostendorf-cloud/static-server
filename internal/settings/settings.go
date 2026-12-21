// SPDX-License-Identifier: Apache-2.0

// Package settings combines the manifest of an image with the environment of
// a container into the settings of one run. The manifest says what a site is
// and which values exist. The environment, set by the operator, wins over it.
package settings

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ostendorf-cloud/static-server/internal/manifest"
	"github.com/ostendorf-cloud/static-server/internal/token"
	"github.com/ostendorf-cloud/static-server/internal/value"
)

// Prefix is the prefix of every environment variable of the server.
const Prefix = "STATIC_SERVER_"

// VarPrefix is the prefix of the variables that set the values of a site.
const VarPrefix = Prefix + "VAR_"

// Defaults of the settings.
const (
	DefaultListenAddr   = ":3000"
	DefaultDir          = "/public"
	DefaultManifestPath = "/static-server.yaml"
)

// Defaults of a run that names its directory as an argument.
const (
	// DirListenAddr binds the loopback address: such a run starts on a machine, not in a container.
	DirListenAddr = "127.0.0.1:3000"
	// ManifestName is the name of the manifest inside the directory.
	ManifestName = "static-server.yaml"
)

// Settings is everything one run of the server needs. It is read once at start.
type Settings struct {
	// ListenAddr is the address the server listens on.
	ListenAddr string
	// MetricsAddr is the address of the metrics endpoint. Empty turns it off.
	MetricsAddr string
	// Dir is the directory with the site.
	Dir string
	// Private lists files below Dir that are never served, such as a manifest inside it.
	Private []string
	// SPA is the mode single page app. Otherwise the mode is site.
	SPA bool
	// PublicURL is the public address of the site with its path, without a trailing slash.
	PublicURL string
	// PublicOrigin and BasePath are the two parts of PublicURL.
	PublicOrigin string
	BasePath     string
	// Values holds every variable and every derived value by name. An unset one is "".
	// The name "origin" holds the public origin.
	Values map[string]string
	// OriginWithBase is the set of root files whose origin includes the base path.
	OriginWithBase map[string]bool
	// RuntimeConfigPath is the path of the generated JSON file, or "".
	RuntimeConfigPath string
	// RuntimeConfig is the content of the generated JSON file.
	RuntimeConfig map[string]string
	// CSP holds the resolved sources of the policy.
	CSP CSP
	// NoIndex sends X-Robots-Tag: noindex, nofollow.
	NoIndex bool
	// Headers are the extra headers of every answer, by canonical name.
	Headers map[string]string
	// WellKnown is the set of names served below /.well-known/.
	WellKnown map[string]bool
	// Immutable and Revalidate are the cache prefixes.
	Immutable  []string
	Revalidate []string
	// NoStore holds the prefixes whose answers get no-store.
	NoStore []string
	// BehindTLSProxy tells the server that a proxy ends TLS in front of it.
	BehindTLSProxy bool
	// HSTSIncludeSubdomains adds includeSubDomains to Strict-Transport-Security.
	HSTSIncludeSubdomains bool
	// MaxConnections is the number of open connections of the site port.
	MaxConnections int
	// ResponseFloor is the shortest time a response may take, and MinRate the slowest rate in
	// bytes per second that it is given time for.
	ResponseFloor time.Duration
	MinRate       int
	// MaxConnectionsPerClient and TrustedProxies bound the connections of one client address.
	MaxConnectionsPerClient int
	TrustedProxies          []netip.Prefix
	// MaxRequestsPerProxy, SlowRate (bytes per second) and SlowShare (percent) bound the slow responses.
	MaxRequestsPerProxy int
	SlowRate            int
	SlowShare           int
	// IdleTimeout is how long a keep-alive connection may wait.
	IdleTimeout time.Duration
	// TLSCertFile and TLSKeyFile turn TLS on. Both are empty or both are set.
	TLSCertFile string
	TLSKeyFile  string
	// Withheld describes files that are never served under any name, by their content: the
	// certificate and the key of TLS.
	Withheld []Content
	// RedirectAddr is the address of the plain HTTP listener that only redirects to HTTPS. Empty
	// turns it off. RedirectHosts are the hosts it may redirect to, each with an optional port.
	RedirectAddr  string
	RedirectHosts []string
	// SocketActivation takes the listeners from systemd instead of opening them.
	SocketActivation bool
	// Watch reads the site again when its files change. It is for local development.
	Watch bool
	// MaxSiteBytes bounds the files of the site, which the server holds in memory.
	MaxSiteBytes int64
	// LogLevel is the minimum level of the log.
	LogLevel slog.Level
	// LogFormat is LogFormatJSON or LogFormatText, or "" when the operator chose none. Then the
	// format follows the output: text on a terminal, JSON anywhere else.
	LogFormat string
}

// The formats of the log.
const (
	LogFormatJSON = "json"
	LogFormatText = "text"
)

// LogFormat reads the format of the log alone, for a message that is written before the settings
// are loaded or because they are wrong. A value that is no format counts as none.
func LogFormat(env map[string]string) string {
	switch v := strings.ToLower(strings.TrimSpace(env[Prefix+"LOG_FORMAT"])); v {
	case LogFormatJSON, LogFormatText:
		return v
	default:
		return ""
	}
}

// Content names a file by what it holds: its size and the SHA-256 hash of its bytes.
type Content struct {
	Size int64
	Sum  [32]byte
}

// CSP holds the sources the manifest adds to the policy, resolved.
type CSP struct {
	Connect         []string
	Img             []string
	WASM            bool
	StyleAttributes bool
}

// Environment returns the variables of the server from a list in the form of
// os.Environ.
func Environment(environ []string) map[string]string {
	env := map[string]string{}
	for _, entry := range environ {
		if name, v, ok := strings.Cut(entry, "="); ok && strings.HasPrefix(name, Prefix) {
			env[name] = v
		}
	}
	return env
}

// Options changes how Load treats missing values.
type Options struct {
	// Sample fills a required variable that is not set with a sample value, for
	// `check`, which runs while an image is built and has no operator values.
	Sample bool
	// Private lists files below the site directory that are never served.
	Private []string
}

// Load combines the manifest with the environment and validates the result. It
// reports every problem at once. A variable of the form STATIC_SERVER_VAR_<NAME>
// that the manifest does not declare is an error, so a typo does not go
// unnoticed. Other unknown names are ignored: a Kubernetes service called
// static-server writes STATIC_SERVER_PORT and similar variables into a pod.
func Load(m manifest.Manifest, env map[string]string, opts Options) (Settings, error) {
	r := reader{env: env}
	s := Settings{
		ListenAddr:     r.value("LISTEN_ADDR", DefaultListenAddr),
		MetricsAddr:    r.value("METRICS_LISTEN_ADDR", ""),
		Dir:            r.value("DIR", DefaultDir),
		Private:        opts.Private,
		OriginWithBase: map[string]bool{},
		Headers:        map[string]string{},
		WellKnown:      map[string]bool{},
		Immutable:      m.Cache.Immutable,
		Revalidate:     m.Cache.Revalidate,
		NoStore:        m.Cache.NoStore,
	}
	r.checkAddr("LISTEN_ADDR", s.ListenAddr)
	if s.MetricsAddr != "" {
		s.MetricsAddr = loopbackDefault(s.MetricsAddr)
		r.checkAddr("METRICS_LISTEN_ADDR", s.MetricsAddr)
		if samePort(s.MetricsAddr, s.ListenAddr) {
			r.fail("METRICS_LISTEN_ADDR", errors.New("must differ from LISTEN_ADDR"))
		}
	}

	mode := strings.ToLower(r.value("MODE", m.Mode))
	switch mode {
	case manifest.ModeSite:
	case manifest.ModeSPA:
		s.SPA = true
	default:
		r.fail("MODE", errors.New("must be site or spa"))
	}

	s.PublicURL = r.public()
	if s.PublicURL == "" {
		_, port, _ := net.SplitHostPort(s.ListenAddr)
		s.PublicURL = "http://localhost"
		if port != "" {
			s.PublicURL += ":" + port
		}
	}
	s.PublicOrigin, s.BasePath = value.Split(s.PublicURL)

	s.Values = r.values(m, s, opts)

	for _, name := range m.OriginWithBase {
		s.OriginWithBase[name] = true
	}
	if rc := m.RuntimeConfig; rc != nil {
		s.RuntimeConfigPath = rc.Path
		s.RuntimeConfig = map[string]string{}
		for _, name := range rc.Variables {
			if v := s.Values[name]; v != "" {
				s.RuntimeConfig[name] = v
			}
		}
	}
	s.CSP = CSP{
		Connect:         resolveSources(m.CSP.Connect, s.Values),
		Img:             resolveSources(m.CSP.Img, s.Values),
		WASM:            bool(m.CSP.WASM),
		StyleAttributes: bool(m.CSP.StyleAttributes),
	}
	s.NoIndex = r.boolean("NOINDEX", bool(m.Robots.NoIndex))
	s.HSTSIncludeSubdomains = m.HSTS.IncludeSubdomains == nil || bool(*m.HSTS.IncludeSubdomains)
	s.MaxConnections = orDefault(m.Limits.MaxConnections, manifest.DefaultMaxConnections)
	s.ResponseFloor = time.Duration(orDefault(m.Limits.ResponseTimeoutFloor, manifest.DefaultResponseFloor)) * time.Second
	s.MinRate = orDefault(m.Limits.MinRate, manifest.DefaultMinRate) << 10
	s.MaxConnectionsPerClient = orDefault(m.Limits.MaxConnectionsPerClient, manifest.DefaultPerClient)
	s.MaxRequestsPerProxy = orDefault(m.Limits.MaxRequestsPerProxy, manifest.DefaultPerProxy)
	s.SlowRate = orDefault(m.Limits.SlowRate, manifest.DefaultSlowRate) << 10
	s.SlowShare = orDefault(m.Limits.SlowShare, manifest.DefaultSlowShare)
	s.IdleTimeout = time.Duration(orDefault(m.Limits.IdleTimeout, manifest.DefaultIdleTimeout)) * time.Second
	for _, entry := range m.Limits.TrustedProxies {
		if prefix, err := manifest.ParseTrusted(entry); err == nil {
			s.TrustedProxies = append(s.TrustedProxies, prefix)
		}
	}
	for name, v := range m.Headers {
		s.Headers[http.CanonicalHeaderKey(name)] = v
	}
	for _, name := range m.WellKnown {
		s.WellKnown[name] = true
	}
	s.BehindTLSProxy = r.boolean("BEHIND_TLS_PROXY", false)

	s.TLSCertFile = r.value("TLS_CERT_FILE", "")
	s.TLSKeyFile = r.value("TLS_KEY_FILE", "")
	if (s.TLSCertFile == "") != (s.TLSKeyFile == "") {
		r.fail("TLS_CERT_FILE", errors.New("TLS_CERT_FILE and TLS_KEY_FILE must be set together"))
	}
	r.redirect(&s)
	s.SocketActivation = r.boolean("SOCKET_ACTIVATION", false)
	// The server holds the site in memory, so its size has a bound that the operator can move.
	s.MaxSiteBytes = int64(DefaultMaxSiteMiB) << 20
	if raw := r.value("MAX_SITE_MIB", ""); raw != "" {
		if n, err := strconv.Atoi(raw); err != nil || n < 1 || n > MaxSiteMiB {
			r.fail("MAX_SITE_MIB", fmt.Errorf("must be a number from 1 to %d", MaxSiteMiB))
		} else {
			s.MaxSiteBytes = int64(n) << 20
		}
	}
	// Watching is for a person who builds a site on this machine. A server that others reach
	// serves what was checked once at start, so watching needs a loopback address of its own.
	if s.Watch = r.boolean("WATCH", false); s.Watch {
		if !loopback(s.ListenAddr) {
			r.fail("WATCH", errors.New("needs a loopback LISTEN_ADDR such as 127.0.0.1:3000: watching is for local development"))
		}
		if s.SocketActivation {
			r.fail("WATCH", errors.New("does not work with SOCKET_ACTIVATION: the address of a socket is not known to be a loopback address"))
		}
	}

	if err := s.LogLevel.UnmarshalText([]byte(r.value("LOG_LEVEL", "info"))); err != nil {
		r.fail("LOG_LEVEL", errors.New("must be debug, info, warn or error"))
	}
	if s.LogFormat = LogFormat(env); s.LogFormat == "" && r.value("LOG_FORMAT", "") != "" {
		r.fail("LOG_FORMAT", errors.New("must be json or text"))
	}
	r.unknownVariables(m)

	if err := errors.Join(r.errs...); err != nil {
		return Settings{}, fmt.Errorf("invalid configuration: %w", err)
	}
	return s, nil
}

// The bound of the site in memory, in MiB: the default and the largest value that can be set.
const (
	DefaultMaxSiteMiB = 1024
	MaxSiteMiB        = 1 << 20
)

// loopback reports whether a listen address names a loopback address and nothing else. An address
// without a host listens on every interface.
func loopback(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.Zone() == "" && ip.IsLoopback()
}

// maxRedirectHosts bounds the list of hosts of the redirect listener.
const maxRedirectHosts = 32

// redirect reads the settings of the listener that sends plain HTTP to HTTPS. It is off without
// an address. It needs TLS in this server, because it sends a visitor to the HTTPS port of this
// server. The hosts are the fixed targets: without a list the one host is that of an https
// PUBLIC_URL.
func (r *reader) redirect(s *Settings) {
	s.RedirectAddr = r.value("REDIRECT_LISTEN_ADDR", "")
	hosts := r.value("REDIRECT_HOSTS", "")
	if s.RedirectAddr == "" {
		if hosts != "" {
			r.fail("REDIRECT_HOSTS", errors.New("needs REDIRECT_LISTEN_ADDR"))
		}
		return
	}
	r.checkAddr("REDIRECT_LISTEN_ADDR", s.RedirectAddr)
	if samePort(s.RedirectAddr, s.ListenAddr) || (s.MetricsAddr != "" && samePort(s.RedirectAddr, s.MetricsAddr)) {
		r.fail("REDIRECT_LISTEN_ADDR", errors.New("must differ from LISTEN_ADDR and METRICS_LISTEN_ADDR"))
	}
	if s.TLSCertFile == "" {
		r.fail("REDIRECT_LISTEN_ADDR", errors.New("needs TLS_CERT_FILE and TLS_KEY_FILE: the redirect leads to the HTTPS port of this server"))
	}
	if hosts == "" {
		origin, found := strings.CutPrefix(s.PublicOrigin, "https://")
		if !found {
			r.fail("REDIRECT_HOSTS", errors.New("is required unless PUBLIC_URL is an https address"))
			return
		}
		hosts = origin
	}
	entries := strings.Split(hosts, ",")
	if len(entries) > maxRedirectHosts {
		r.fail("REDIRECT_HOSTS", fmt.Errorf("has more than %d hosts", maxRedirectHosts))
		return
	}
	seen := map[string]bool{}
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		origin, err := value.ParseOrigin("https://" + entry)
		if err != nil || origin != "https://"+entry {
			r.fail("REDIRECT_HOSTS", fmt.Errorf("%q is not a host like example.com or example.com:8443, in lower case", entry))
			continue
		}
		name := entry
		if h, _, err := net.SplitHostPort(entry); err == nil {
			name = h
		}
		if seen[name] {
			r.fail("REDIRECT_HOSTS", fmt.Errorf("names the host %s twice", name))
			continue
		}
		seen[name] = true
		s.RedirectHosts = append(s.RedirectHosts, entry)
	}
}

// ListenAddr reads the one setting the health check needs, and whether it uses TLS.
func ListenAddr(env map[string]string) (addr string, useTLS bool, err error) {
	r := reader{env: env}
	addr = r.value("LISTEN_ADDR", DefaultListenAddr)
	r.checkAddr("LISTEN_ADDR", addr)
	if err := errors.Join(r.errs...); err != nil {
		return "", false, fmt.Errorf("invalid configuration: %w", err)
	}
	return addr, r.value("TLS_CERT_FILE", "") != "", nil
}

// ManifestPath returns the path of the manifest and whether the operator chose it.
func ManifestPath(env map[string]string) (path string, explicit bool) {
	if v := strings.TrimSpace(env[Prefix+"MANIFEST"]); v != "" {
		return v, true
	}
	return DefaultManifestPath, false
}

// samePort reports whether two listen addresses would take the same port on one interface.
func samePort(a, b string) bool {
	hostA, portA, errA := net.SplitHostPort(a)
	hostB, portB, errB := net.SplitHostPort(b)
	if errA != nil || errB != nil || portA != portB {
		return false
	}
	unspecified := func(h string) bool { ip := net.ParseIP(h); return h == "" || (ip != nil && ip.IsUnspecified()) }
	return hostA == hostB || unspecified(hostA) || unspecified(hostB)
}

func orDefault(v, fallback int) int {
	if v == 0 {
		return fallback
	}
	return v
}

// loopbackDefault binds an address that names only a port, such as :9091 or 9091, to the loopback
// interface. The metrics have no sign-in, so the operator names any other interface on purpose.
func loopbackDefault(addr string) string {
	if strings.HasPrefix(addr, ":") {
		return "127.0.0.1" + addr
	}
	if !strings.Contains(addr, ":") {
		return "127.0.0.1:" + addr
	}
	return addr
}

func resolveSources(sources []string, values map[string]string) []string {
	var out []string
	for _, source := range sources {
		name := manifest.SourceReference(source)
		if name == "" {
			if origin, err := value.ParseSource(source, true); err == nil {
				out = append(out, origin)
			} else {
				out = append(out, source)
			}
			continue
		}
		if values[name] == "" {
			continue
		}
		origin, _ := value.Split(values[name])
		out = append(out, origin)
	}
	return out
}

type reader struct {
	env  map[string]string
	errs []error
}

func (r *reader) fail(name string, err error) {
	r.errs = append(r.errs, fmt.Errorf("%s%s: %w", Prefix, name, err))
}

// value returns the trimmed variable, or the fallback when it is empty.
func (r *reader) value(name, fallback string) string {
	if v := strings.TrimSpace(r.env[Prefix+name]); v != "" {
		return v
	}
	return fallback
}

func (r *reader) boolean(name string, fallback bool) bool {
	switch v := strings.ToLower(r.value(name, "")); v {
	case "":
		return fallback
	case "true", "1":
		return true
	case "false", "0":
		return false
	default:
		r.fail(name, errors.New("must be true or false"))
		return fallback
	}
}

func (r *reader) checkAddr(name, addr string) {
	if _, port, err := net.SplitHostPort(addr); err != nil {
		r.fail(name, errors.New("must be host:port or :port"))
	} else if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		r.fail(name, errors.New("must have a port between 1 and 65535"))
	}
}

func (r *reader) public() string {
	raw := r.value("PUBLIC_URL", "")
	if raw == "" {
		return ""
	}
	public, err := value.ParsePublicURL(raw)
	if err != nil {
		r.fail("PUBLIC_URL", err)
		return ""
	}
	return public
}

// values resolves every variable: the environment, then the default of the manifest.
func (r *reader) values(m manifest.Manifest, s Settings, opts Options) map[string]string {
	values := map[string]string{token.NameOrigin: s.PublicOrigin}
	for name, v := range m.Variables {
		key := strings.ToUpper(name)
		raw := strings.TrimSpace(r.env[VarPrefix+key])
		if raw == "" {
			raw = v.Default
		}
		if raw == "" {
			if bool(v.Required) && opts.Sample {
				raw = sample(v.Type)
			} else if bool(v.Required) {
				r.fail("VAR_"+key, errors.New("is required"))
			}
			values[name] = raw
			continue
		}
		parsed, err := value.Parse(v.Type, raw)
		if err != nil {
			r.fail("VAR_"+key, err)
		}
		values[name] = parsed
	}
	for name, d := range m.Derived {
		values[name] = derive(d, values[d.Of], s.PublicOrigin)
	}
	return values
}

// sample is a value of the type that stands in for a required variable in a check.
func sample(t value.Type) string {
	switch t {
	case value.URL:
		return "https://sample.example.com"
	case value.Path:
		return "/sample"
	case value.Text:
	}
	return "sample"
}

// derive computes a derived value. It is empty unless the variable is set and is on the origin of the site.
func derive(d manifest.Derived, of, publicOrigin string) string {
	if of == "" {
		return ""
	}
	origin, base := value.Split(of)
	if origin != publicOrigin {
		return ""
	}
	if d.As == manifest.AsURL {
		return strings.TrimRight(of, "/") + d.Suffix
	}
	switch {
	case d.Suffix != "":
		return base + d.Suffix
	case base != "":
		return base + "/"
	default:
		return ""
	}
}

// unknownVariables fails for a STATIC_SERVER_VAR_ name the manifest does not declare.
func (r *reader) unknownVariables(m manifest.Manifest) {
	var names []string
	for name := range r.env {
		if rest, ok := strings.CutPrefix(name, VarPrefix); ok {
			if _, declared := m.Variables[strings.ToLower(rest)]; !declared || strings.ToUpper(rest) != rest {
				names = append(names, name)
			}
		}
	}
	sort.Strings(names)
	for _, name := range names {
		r.errs = append(r.errs, fmt.Errorf("%s: the manifest declares no such variable", name))
	}
}

// Getenv returns the variables of the server from the process environment.
func Getenv() map[string]string { return Environment(os.Environ()) }
