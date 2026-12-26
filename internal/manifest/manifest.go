// SPDX-License-Identifier: Apache-2.0

// Package manifest reads and validates the manifest of a site image: the file
// that says what the site is and which values an operator may set.
package manifest

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"regexp"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/ostendorf-cloud/static-server/internal/token"
	"github.com/ostendorf-cloud/static-server/internal/value"
)

// MaxBytes is the largest manifest the server reads.
const MaxBytes = 64 << 10

// The modes of a site.
const (
	// ModeSite serves a set of real pages. A path that is no file answers 404.
	ModeSite = "site"
	// ModeSPA serves a single page app. A path without an extension that is no
	// file answers the index.
	ModeSPA = "spa"
)

// The forms of a derived value.
const (
	AsPath = "path"
	AsURL  = "url"
)

// Bool is a boolean that accepts only the YAML values true and false. A quoted "yes", the word
// yes and the number 1 are errors, so a setting never means something else than it says.
type Bool bool

// UnmarshalYAML reads a strict boolean.
func (b *Bool) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind != yaml.ScalarNode || node.Tag != "!!bool" || (node.Value != "true" && node.Value != "false") {
		return fmt.Errorf("line %d: must be true or false", node.Line)
	}
	*b = node.Value == "true"
	return nil
}

// Whole is a number that accepts only a YAML integer. A quoted "50", 50.0 and 1e1 are errors.
type Whole int

// UnmarshalYAML reads a strict whole number.
func (w *Whole) UnmarshalYAML(node *yaml.Node) error {
	var n int
	if node.Kind != yaml.ScalarNode || node.Tag != "!!int" || node.Decode(&n) != nil {
		return fmt.Errorf("line %d: must be a whole number", node.Line)
	}
	*w = Whole(n)
	return nil
}

// Manifest is the content of the manifest file.
type Manifest struct {
	// Mode is site or spa. The default is site.
	Mode string `yaml:"mode"`
	// Variables are the values an operator sets with STATIC_SERVER_VAR_<NAME>.
	Variables map[string]Variable `yaml:"variables"`
	// Derived are values that the server computes from a variable and from the
	// public address.
	Derived map[string]Derived `yaml:"derived"`
	// OriginWithBase lists files in the root of the site whose origin placeholder
	// stands for the origin and the base path.
	OriginWithBase []string `yaml:"origin_with_base"`
	// RuntimeConfig makes the server write a JSON file from some variables.
	RuntimeConfig *RuntimeConfig `yaml:"runtime_config"`
	// CSP extends the content security policy.
	CSP CSP `yaml:"csp"`
	// Robots sets the search engine headers.
	Robots Robots `yaml:"robots"`
	// Headers are extra headers of every answer.
	Headers map[string]string `yaml:"headers"`
	// WellKnown lists the names below /.well-known/ that the server may serve.
	WellKnown []string `yaml:"well_known"`
	// Cache sets the cache rules of paths.
	Cache Cache `yaml:"cache"`
	// HSTS sets Strict-Transport-Security.
	HSTS HSTS `yaml:"hsts"`
	// Limits bound the connections and the time of a response.
	Limits Limits `yaml:"limits"`
}

// HSTS sets Strict-Transport-Security.
type HSTS struct {
	// IncludeSubdomains adds includeSubDomains. The default is true.
	IncludeSubdomains *Bool `yaml:"include_subdomains"`
}

// Limits bound what a client can hold. A number is nil only when the manifest writes null for it:
// the YAML library then sets the pointer to nil without a call of UnmarshalYAML. A key that is
// missing keeps the default.
type Limits struct {
	// MaxConnections is the number of open connections. The default is 1000.
	MaxConnections *Whole `yaml:"max_connections"`
	// ResponseTimeoutFloor is the shortest time in seconds a response may take. The default is 30.
	ResponseTimeoutFloor *Whole `yaml:"response_timeout_floor"`
	// MinRate is the slowest rate in KiB per second that a response is given time for. The
	// time of a response is its size divided by this rate, at least the floor. The default is 32.
	MinRate *Whole `yaml:"min_rate"`
	// MaxConnectionsPerClient is how many connections one client address may hold. The default is 100.
	MaxConnectionsPerClient *Whole `yaml:"max_connections_per_client"`
	// TrustedProxies lists addresses or networks of proxies in front of the server. A connection from
	// one of them is exempt from the per-address limit, and a request through it is limited by the
	// last entry of all X-Forwarded-For lines. Without the list the header is never read.
	TrustedProxies []string `yaml:"trusted_proxies"`
	// MaxRequestsPerProxy is how many requests of a trusted proxy that sends no usable X-Forwarded-For
	// run at once. The default is 1000.
	MaxRequestsPerProxy *Whole `yaml:"max_requests_per_proxy"`
	// SlowRate is the rate in KiB per second under which a response counts as slow. The default is 256.
	SlowRate *Whole `yaml:"slow_rate"`
	// SlowShare is the percent of the connection slots that slow responses may hold. The default is 50.
	SlowShare *Whole `yaml:"slow_share"`
	// IdleTimeout is how long in seconds a keep-alive connection may wait for its next request. The default is 10.
	IdleTimeout *Whole `yaml:"idle_timeout"`
}

// The defaults of the limits.
const (
	DefaultMaxConnections = 1000
	DefaultResponseFloor  = 30
	DefaultMinRate        = 32
	DefaultPerClient      = 100
	DefaultIdleTimeout    = 10
	DefaultPerProxy       = 1000
	DefaultSlowRate       = 256
	DefaultSlowShare      = 50
)

// DefaultLimits returns the limits of a manifest that names none.
func DefaultLimits() Limits {
	whole := func(n Whole) *Whole { return &n }
	return Limits{
		MaxConnections:          whole(DefaultMaxConnections),
		ResponseTimeoutFloor:    whole(DefaultResponseFloor),
		MinRate:                 whole(DefaultMinRate),
		MaxConnectionsPerClient: whole(DefaultPerClient),
		IdleTimeout:             whole(DefaultIdleTimeout),
		MaxRequestsPerProxy:     whole(DefaultPerProxy),
		SlowRate:                whole(DefaultSlowRate),
		SlowShare:               whole(DefaultSlowShare),
	}
}

// Variable declares one value an operator may set.
type Variable struct {
	Type     value.Type `yaml:"type"`
	Required Bool       `yaml:"required"`
	Default  string     `yaml:"default"`
}

// Derived declares a value computed from a variable of type url.
type Derived struct {
	// Of is the variable the value comes from.
	Of string `yaml:"of"`
	// As is path or url.
	As string `yaml:"as"`
	// Suffix is appended to the path or the address.
	Suffix string `yaml:"suffix"`
}

// RuntimeConfig describes the generated JSON file.
type RuntimeConfig struct {
	// Path is where the file is served, for example /config.json.
	Path string `yaml:"path"`
	// Variables are the variables the file holds. An unset one is left out.
	Variables []string `yaml:"variables"`
}

// CSP extends the content security policy with sources.
type CSP struct {
	// Connect lists the sources of connect-src besides 'self'.
	Connect []string `yaml:"connect"`
	// Img lists the sources of img-src besides 'self' and data:.
	Img []string `yaml:"img"`
	// WASM allows WebAssembly in script-src.
	WASM Bool `yaml:"wasm"`
	// StyleAttributes allows the style attributes the pages hold, by hash.
	StyleAttributes Bool `yaml:"style_attributes"`
	// AllowWildcardHosts allows one wildcard label in front of a host, such as https://*.example.com.
	AllowWildcardHosts Bool `yaml:"allow_wildcard_hosts"`
}

// Robots sets the search engine headers.
type Robots struct {
	// NoIndex sends X-Robots-Tag: noindex, nofollow on every answer.
	NoIndex Bool `yaml:"noindex"`
}

// Cache sets the cache rules of files below path prefixes.
type Cache struct {
	// Immutable lists prefixes of files that carry a content hash in their name.
	Immutable []string `yaml:"immutable"`
	// Revalidate lists prefixes inside an immutable one that are revalidated.
	Revalidate []string `yaml:"revalidate"`
	// NoStore lists prefixes of files that a cache never stores.
	NoStore []string `yaml:"no_store"`
}

var (
	wellKnownPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	rootFilePattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	prefixPattern    = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9._~-]*/)+$`)
	suffixPattern    = regexp.MustCompile(`^(/[A-Za-z0-9][A-Za-z0-9._~-]*)+/?$`)
	headerName       = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9-]{0,63}$`)
	reference        = regexp.MustCompile(`^\$\{([a-z][a-z0-9_]*)\}$`)
)

// protectedHeaders cannot be set in the manifest: the server owns them.
var protectedHeaders = []string{
	"allow", "cache-control", "connection", "content-encoding", "content-length", "content-security-policy",
	"content-type", "cross-origin-opener-policy", "etag", "keep-alive", "last-modified", "referrer-policy",
	"set-cookie", "strict-transport-security", "transfer-encoding", "vary", "x-content-type-options",
	"x-request-id", "x-robots-tag", "refresh", "location",
}

const (
	maxEntries = 16
	maxHeader  = 1024
)

// Parse reads a manifest and validates it. An empty file is an empty manifest.
// A key the server does not know, a second document and a value of the wrong
// type are errors.
func Parse(r io.Reader) (Manifest, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxBytes+1))
	if err != nil {
		return Manifest{}, fmt.Errorf("read the manifest: %w", err)
	}
	if len(data) > MaxBytes {
		return Manifest{}, fmt.Errorf("the manifest is larger than %d bytes", MaxBytes)
	}
	m := Manifest{Limits: DefaultLimits()}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&m); err != nil && !errors.Is(err, io.EOF) {
		return Manifest{}, fmt.Errorf("parse the manifest: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return Manifest{}, errors.New("the manifest has more than one document")
	}
	if m.Mode == "" {
		m.Mode = ModeSite
	}
	if err := m.Validate(); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// Validate checks every field and reports every problem at once.
func (m Manifest) Validate() error {
	var errs []error
	fail := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }

	if m.Mode != ModeSite && m.Mode != ModeSPA {
		fail("mode: must be %s or %s", ModeSite, ModeSPA)
	}
	for _, name := range sortedKeys(m.Variables) {
		v := m.Variables[name]
		if !token.NamePattern.MatchString(name) || name == token.NameOrigin || name == token.NameBase {
			fail("variables.%s: the name must be lower case letters, digits and underscores, start with a letter and not be origin or base", name)
		}
		if !value.Valid(v.Type) {
			fail("variables.%s.type: must be url, path or text", name)
			continue
		}
		if v.Required && v.Default != "" {
			fail("variables.%s: a required variable has no default", name)
		}
		if v.Default != "" {
			if _, err := value.Parse(v.Type, v.Default); err != nil {
				fail("variables.%s.default: %v", name, err)
			}
		}
	}
	for _, name := range sortedKeys(m.Derived) {
		d := m.Derived[name]
		_, clash := m.Variables[name]
		if !token.NamePattern.MatchString(name) || name == token.NameOrigin || name == token.NameBase || clash {
			fail("derived.%s: the name must be a free name like a variable name", name)
		}
		if v, ok := m.Variables[d.Of]; !ok || v.Type != value.URL {
			fail("derived.%s.of: must name a variable of type url", name)
		}
		if d.As != AsPath && d.As != AsURL {
			fail("derived.%s.as: must be path or url", name)
		}
		if d.Suffix != "" && !suffixPattern.MatchString(d.Suffix) {
			fail("derived.%s.suffix: must be a path like /sitemap.xml", name)
		}
	}
	for _, name := range m.OriginWithBase {
		if !rootFilePattern.MatchString(name) {
			fail("origin_with_base: %q must be the name of a file in the root of the site", name)
		}
	}
	if rc := m.RuntimeConfig; rc != nil {
		if _, err := value.ParsePath(rc.Path); err != nil || !strings.HasSuffix(rc.Path, ".json") {
			fail("runtime_config.path: must be a path to a .json file like /config.json")
		}
		if len(rc.Variables) == 0 {
			fail("runtime_config.variables: must name at least one variable")
		}
		seen := map[string]bool{}
		for _, name := range rc.Variables {
			if _, ok := m.Variables[name]; !ok {
				fail("runtime_config.variables: %q is not a declared variable", name)
			}
			if seen[name] {
				fail("runtime_config.variables: %q is listed twice", name)
			}
			seen[name] = true
		}
	}
	m.validateSources(fail, "csp.connect", m.CSP.Connect)
	m.validateSources(fail, "csp.img", m.CSP.Img)
	m.validateLimits(fail)
	for name, v := range m.Headers {
		switch {
		case !headerName.MatchString(name):
			fail("headers.%s: not a header name", name)
		case slices.Contains(protectedHeaders, strings.ToLower(name)):
			fail("headers.%s: the server owns this header", name)
		case strings.EqualFold(name, "Access-Control-Allow-Origin") && !singleOrigin(v):
			fail("headers.%s: the value must be one origin like https://app.example.com, no wildcard", name)
		case len(v) > maxHeader || strings.IndexFunc(v, func(c rune) bool { return c < 0x20 || c > 0x7e }) >= 0 || token.ContainsMarker(v):
			fail("headers.%s: the value must be printable ASCII of at most %d bytes", name, maxHeader)
		}
	}
	for _, name := range m.WellKnown {
		if !wellKnownPattern.MatchString(name) {
			fail("well_known: %q is not a plain lower case name", name)
		}
	}
	for _, list := range []struct {
		key     string
		entries []string
	}{{"cache.immutable", m.Cache.Immutable}, {"cache.revalidate", m.Cache.Revalidate}, {"cache.no_store", m.Cache.NoStore}} {
		for _, p := range list.entries {
			if !prefixPattern.MatchString(p) {
				fail("%s: %q must be a path prefix like assets/ with plain segments and a trailing slash", list.key, p)
			}
		}
	}
	for _, p := range m.Cache.Revalidate {
		if !slices.ContainsFunc(m.Cache.Immutable, func(i string) bool { return strings.HasPrefix(p, i) }) {
			fail("cache.revalidate: %q is not inside an immutable prefix", p)
		}
	}
	return errors.Join(errs...)
}

func (m Manifest) validateSources(fail func(string, ...any), key string, sources []string) {
	if len(sources) > maxEntries {
		fail("%s: at most %d entries", key, maxEntries)
	}
	for _, s := range sources {
		if match := reference.FindStringSubmatch(s); match != nil {
			if v, ok := m.Variables[match[1]]; !ok || v.Type != value.URL {
				fail("%s: %q must name a variable of type url", key, s)
			}
			continue
		}
		if _, err := value.ParseSource(s, bool(m.CSP.AllowWildcardHosts)); err != nil {
			fail("%s: %q must be an origin, data:, blob: or a reference like ${name}; a wildcard host needs csp.allow_wildcard_hosts and a scheme-wide wildcard is never allowed", key, s)
		}
	}
}

func singleOrigin(v string) bool {
	origin, err := value.ParseOrigin(v)
	return err == nil && origin == v
}

func (m Manifest) validateLimits(fail func(string, ...any)) {
	l := m.Limits
	for _, n := range []struct {
		key      string
		value    *Whole
		min, max Whole
		unit     string
	}{
		{"max_connections", l.MaxConnections, 1, 100000, ""},
		{"response_timeout_floor", l.ResponseTimeoutFloor, 5, 3600, " seconds"},
		{"max_connections_per_client", l.MaxConnectionsPerClient, 1, 100000, ""},
		{"max_requests_per_proxy", l.MaxRequestsPerProxy, 1, 1000000, ""},
		{"slow_rate", l.SlowRate, 1, 1048576, " KiB per second"},
		{"slow_share", l.SlowShare, 1, 100, " percent"},
		{"idle_timeout", l.IdleTimeout, 1, 600, " seconds"},
		{"min_rate", l.MinRate, 1, 1048576, " KiB per second"},
	} {
		if n.value == nil || *n.value < n.min || *n.value > n.max {
			fail("limits.%s: must be a whole number from %d to %d%s", n.key, n.min, n.max, n.unit)
		}
	}
	for _, entry := range l.TrustedProxies {
		if _, err := ParseTrusted(entry); err != nil {
			fail("limits.trusted_proxies: %q is no IP address or network like 10.0.0.0/8", entry)
		}
	}
}

// ParseTrusted reads an address or a network of a trusted proxy.
func ParseTrusted(entry string) (netip.Prefix, error) {
	if prefix, err := netip.ParsePrefix(entry); err == nil {
		return prefix.Masked(), nil
	}
	addr, err := netip.ParseAddr(entry)
	if err != nil {
		return netip.Prefix{}, err
	}
	return netip.PrefixFrom(addr, addr.BitLen()), nil
}

// SourceReference returns the variable a source of csp names, or "".
func SourceReference(source string) string {
	if match := reference.FindStringSubmatch(source); match != nil {
		return match[1]
	}
	return ""
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
