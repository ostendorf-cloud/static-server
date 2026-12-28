// SPDX-License-Identifier: Apache-2.0

package serve

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ostendorf-cloud/static-server/internal/metrics"
	"github.com/ostendorf-cloud/static-server/internal/settings"
)

const (
	// ShutdownTimeout is how long running requests get to finish after the
	// server was told to stop.
	ShutdownTimeout = 10 * time.Second

	// HealthPath answers while the process serves.
	HealthPath = "/healthz"

	// DefaultIdleTimeout is how long a keep-alive connection may wait for its next request.
	DefaultIdleTimeout = 10 * time.Second

	// HeaderLimit is the size of the request line and the headers together: 16 KiB. The Go server
	// reads 4096 bytes more than MaxHeaderBytes, so the field takes that margin off.
	HeaderLimit    = 16 << 10
	goHeaderMargin = 4096
	headerRequest  = "X-Request-ID"
	hstsValue      = "max-age=31536000"
	hstsSubdomain  = "; includeSubDomains"
	// maxStreams is how many requests one HTTP/2 connection may have open at once.
	maxStreams = 100
)

type ctxKey int

const keyLogger ctxKey = iota

func loggerFrom(ctx context.Context) *slog.Logger {
	if l, ok := ctx.Value(keyLogger).(*slog.Logger); ok {
		return l
	}
	return slog.Default()
}

// Options is what the handler needs besides the app.
type Options struct {
	// BasePath is the path the site is served below, "" at the root of a host.
	BasePath string
	// LanguageStarts is sorted by lower-case tag. DefaultStart is the fallback path.
	LanguageStarts []settings.LanguageStart
	DefaultStart   string
	// BehindTLSProxy sends Strict-Transport-Security on every answer.
	BehindTLSProxy bool
	// NoIndex sends X-Robots-Tag: noindex, nofollow on every answer.
	NoIndex bool
	// Headers are extra headers of every answer.
	Headers map[string]string
	// HSTSIncludeSubdomains adds includeSubDomains to Strict-Transport-Security.
	HSTSIncludeSubdomains bool
	// ResponseFloor and MinRate bound the time of a response: its size divided by MinRate
	// bytes per second, at least ResponseFloor. The time does not move when the client reads.
	ResponseFloor time.Duration
	MinRate       int
	// Stopping is closed when the shutdown began. From then on the health endpoint answers 503,
	// so a load balancer that still holds a connection takes the server out. Nil never stops.
	Stopping <-chan struct{}
	// Limiter bounds the running requests of one client behind a trusted proxy. Its refusal is
	// an answer like any other, with the security headers, a log line and a metric. Nil for none.
	Limiter *Limiter
}

// OptionsOf takes the options of the handler from the settings.
func OptionsOf(s settings.Settings) Options {
	return Options{
		LanguageStarts: s.LanguageStarts, DefaultStart: s.DefaultStart,
		BasePath: s.BasePath, BehindTLSProxy: s.BehindTLSProxy, NoIndex: s.NoIndex, Headers: s.Headers,
		HSTSIncludeSubdomains: s.HSTSIncludeSubdomains, ResponseFloor: s.ResponseFloor, MinRate: s.MinRate,
	}
}

// Handler is the whole server: request ID and log line, security headers,
// limit of a proxy client, method check, health endpoint and the app.
func Handler(app *App, o Options, logger *slog.Logger, m *metrics.Metrics) http.Handler {
	base := o.BasePath
	var h http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == HealthPath || (base != "" && r.URL.Path == base+HealthPath) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			select {
			case <-o.Stopping:
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"status":"stopping"}`))
			default:
				_, _ = w.Write([]byte(`{"status":"ok"}`))
			}
			return
		}
		root := len(o.LanguageStarts) > 0 && r.URL.EscapedPath() == base+"/"
		if base != "" {
			switch {
			case r.URL.Path == base:
				target := base + "/" + redirectQuery(r)
				// It carries the query, so it follows the no_store rule of the page it leads to.
				if app.underNoStore(app.view.files[indexName]) {
					w.Header().Set("Cache-Control", cacheNoStore)
				}
				// The target starts with the configured path, so it stays on this host.
				http.Redirect(w, r, target, http.StatusMovedPermanently) //nolint:gosec // Not an open redirect.
				return
			case strings.HasPrefix(r.URL.Path, base+"/"):
				inner := r.Clone(r.Context())
				inner.URL.Path = strings.TrimPrefix(r.URL.Path, base)
				inner.URL.RawPath = ""
				r = inner
			default:
				// The site lives below its base path only.
				w.Header().Set("Cache-Control", "no-store")
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
		}
		if root {
			target := base + o.languageStart(r.Header.Values("Accept-Language")) + redirectQuery(r)
			w.Header().Add("Vary", "Accept-Language")
			w.Header().Set("Cache-Control", cacheNoStore)
			http.Redirect(w, r, target, http.StatusTemporaryRedirect) //nolint:gosec // Only validated site paths can be selected.
			return
		}
		app.ServeHTTP(w, r)
	})
	h = methodMiddleware(h)
	if o.Limiter != nil {
		h = o.Limiter.Requests(h)
	}
	h = securityHeaders(h, app.BaseCSP(), o)
	return observe(h, logger, m, app.ConfigPath(), o)
}

// methodMiddleware answers everything but GET and HEAD with 405.
func methodMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// securityHeaders sets the headers of every answer. A document overrides the
// policy with its own, which holds the hashes of its inline code.
func securityHeaders(next http.Handler, csp string, o Options) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		for name, v := range o.Headers {
			h.Set(name, v)
		}
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		if o.BehindTLSProxy || r.TLS != nil {
			value := hstsValue
			if o.HSTSIncludeSubdomains {
				value += hstsSubdomain
			}
			h.Set("Strict-Transport-Security", value)
		}
		if o.NoIndex {
			h.Set("X-Robots-Tag", "noindex, nofollow")
		}
		next.ServeHTTP(w, r)
	})
}

// recorder remembers the status and the size of an answer, and sets the time it may take.
type recorder struct {
	http.ResponseWriter
	rc       *http.ResponseController
	floor    time.Duration
	minRate  int
	status   int
	bytes    int
	deadline bool
}

// limit sets the write deadline of the answer once, when its size is known. The time is the size
// divided by the slowest rate, at least the floor. It does not move when the client reads, so a
// client that reads a byte at a time cannot hold the connection longer than that.
func (r *recorder) limit() {
	if r.deadline {
		return
	}
	r.deadline = true
	allowed := r.floor
	if size, err := strconv.ParseInt(r.Header().Get("Content-Length"), 10, 64); err == nil && r.minRate > 0 {
		if byRate := time.Duration(size) * time.Second / time.Duration(r.minRate); byRate > allowed {
			allowed = byRate
		}
	}
	_ = r.rc.SetWriteDeadline(time.Now().Add(allowed)) // Not every writer supports it.
}

func (r *recorder) WriteHeader(status int) {
	r.limit()
	if r.status == 0 {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *recorder) Write(b []byte) (int, error) {
	r.limit()
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += n
	return n, err
}

// Unwrap lets http.ResponseController reach the real writer.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// WithResponseLimits gives every answer of next a time of at most its size divided by minRate
// bytes per second, at least floor. The time does not move while the client reads.
func WithResponseLimits(next http.Handler, floor time.Duration, minRate int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &recorder{ResponseWriter: w, rc: http.NewResponseController(w), floor: floor, minRate: minRate}
		next.ServeHTTP(rec, r)
	})
}

// observe sets the request ID and writes one log line per request. The probe
// of the health check logs at debug level.
func observe(next http.Handler, logger *slog.Logger, m *metrics.Metrics, configPath string, o Options) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := r.Header.Get(headerRequest)
		if !validRequestID(id) {
			id = newRequestID()
		}
		w.Header().Set(headerRequest, id)
		reqLogger := logger.With("request_id", id)
		ctx := context.WithValue(r.Context(), keyLogger, reqLogger)
		r = r.WithContext(ctx)

		rec := &recorder{ResponseWriter: w, rc: http.NewResponseController(w), floor: o.ResponseFloor, minRate: o.MinRate}
		if rec.floor == 0 {
			rec.floor = 30 * time.Second
		}
		defer func() {
			status := rec.status
			if status == 0 {
				status = http.StatusOK
			}
			if m != nil {
				m.Observe(pathKind(r.URL.Path, status, configPath), status, time.Since(start))
			}
			level := slog.LevelInfo
			switch {
			case r.URL.Path == HealthPath:
				level = slog.LevelDebug
			case status >= http.StatusInternalServerError:
				level = slog.LevelError
			}
			reqLogger.Log(ctx, level, "request",
				"method", r.Method,
				"path", r.URL.Path,
				"status", status,
				"bytes", rec.bytes,
				"duration_ms", time.Since(start).Milliseconds(),
			)
		}()
		next.ServeHTTP(rec, r)
	})
}

// pathKind sorts a request into one of the fixed kinds of the metrics.
func pathKind(urlPath string, status int, configPath string) string {
	clean := cleanPath(urlPath)
	switch {
	case strings.HasSuffix(clean, HealthPath):
		return metrics.KindHealth
	case configPath != "" && strings.HasSuffix(clean, configPath):
		return metrics.KindConfig
	case status == http.StatusNotFound || status == http.StatusMethodNotAllowed:
		return metrics.KindNotFound
	case strings.Contains(clean[strings.LastIndex(clean, "/")+1:], "."):
		return metrics.KindAsset
	default:
		return metrics.KindIndex
	}
}

func validRequestID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, c := range id {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
		default:
			return false
		}
	}
	return true
}

func newRequestID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "unknown"
	}
	return hex.EncodeToString(b[:])
}

// NewServer returns the HTTP server with its timeouts and its size limit for
// headers. Its errors go to the log as JSON.
func NewServer(addr string, h http.Handler, logger *slog.Logger) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       DefaultIdleTimeout,
		MaxHeaderBytes:    HeaderLimit - goHeaderMargin,
		HTTP2:             &http.HTTP2Config{MaxConcurrentStreams: maxStreams},
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
}

// MetricsHandler gives the answers of the metrics port the same kind of headers as the site: the
// port has no sign-in, so it must not be framed, sniffed or cached.
func MetricsHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// Service is a server with the listener it serves on. With TLS the server
// takes its certificate from its TLSConfig.
type Service struct {
	Server   *http.Server
	Listener net.Listener
	TLS      bool
}

// TLSConfig returns the settings of TLS: version 1.3 only, so no cipher suite
// is left to choose, and the certificate from getCertificate on every handshake.
func TLSConfig(getCertificate func(*tls.ClientHelloInfo) (*tls.Certificate, error)) *tls.Config {
	return &tls.Config{
		MinVersion:     tls.VersionTLS13,
		GetCertificate: getCertificate,
		NextProtos:     []string{"h2", "http/1.1"},
	}
}

// Run serves every service until ctx ends or one fails, then stops accepting
// and waits for running requests up to ShutdownTimeout. A clean stop returns
// nil.
func Run(ctx context.Context, logger *slog.Logger, services ...Service) error {
	failed := make(chan error, len(services))
	for _, svc := range services {
		logger.InfoContext(ctx, "listening", "addr", svc.Listener.Addr().String(), "tls", svc.TLS)
		go func() {
			var err error
			if svc.TLS {
				err = svc.Server.ServeTLS(svc.Listener, "", "")
			} else {
				err = svc.Server.Serve(svc.Listener)
			}
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				failed <- fmt.Errorf("serve %s: %w", svc.Server.Addr, err)
			}
		}()
	}

	var runErr error
	select {
	case <-ctx.Done():
		logger.InfoContext(ctx, "shutting down")
	case runErr = <-failed:
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ShutdownTimeout)
	defer cancel()
	for _, svc := range services {
		if err := svc.Server.Shutdown(shutdownCtx); err != nil {
			_ = svc.Server.Close()
			runErr = errors.Join(runErr, fmt.Errorf("shut down %s: %w", svc.Server.Addr, err))
		}
	}
	return runErr
}
