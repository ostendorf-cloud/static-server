// SPDX-License-Identifier: Apache-2.0

package serve_test

import (
	"bufio"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ostendorf-cloud/static-server/internal/serve"
)

// limited starts a server behind a limiter and returns its address.
func limited(t *testing.T, limiter *serve.Limiter, handler http.Handler) string {
	t.Helper()
	addr, _ := limitedWithIdle(t, limiter, handler)
	return addr
}

// limitedWithIdle starts a server behind a limiter. The channel gets a value each time the limiter
// has marked a connection as idle. A client has its answer before the server marks the connection,
// so a test that depends on the order of the idle connections waits for the value.
func limitedWithIdle(t *testing.T, limiter *serve.Limiter, handler http.Handler) (string, <-chan struct{}) {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	idle := make(chan struct{}, 64)
	srv := serve.NewServer("", limiter.Requests(handler), slog.New(slog.DiscardHandler))
	srv.ConnState = func(c net.Conn, state http.ConnState) {
		limiter.ConnState(c, state)
		if state == http.StateIdle {
			select {
			case idle <- struct{}{}:
			default:
			}
		}
	}
	go func() { _ = srv.Serve(limiter.Listener(ln)) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String(), idle
}

// awaitIdle waits until the limiter has marked one more connection as idle.
func awaitIdle(t *testing.T, idle <-chan struct{}) {
	t.Helper()
	select {
	case <-idle:
	case <-time.After(5 * time.Second):
		t.Fatal("the server did not mark the connection as idle")
	}
}

var ok = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") })

// keepAlive opens a connection, sends one request and reads its whole answer, so the connection
// stays open and idle.
func keepAlive(t *testing.T, addr string) (net.Conn, *bufio.Reader) {
	t.Helper()
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	r := bufio.NewReader(conn)
	if status := request(t, conn, r, ""); status != http.StatusOK {
		t.Fatalf("status %d", status)
	}
	return conn, r
}

func request(t *testing.T, conn net.Conn, r *bufio.Reader, extra string) int {
	t.Helper()
	if _, err := io.WriteString(conn, "GET / HTTP/1.1\r\nHost: x\r\n"+extra+"\r\n"); err != nil {
		return 0
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		return 0
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode
}

func closed(conn net.Conn) bool {
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	_, err := conn.Read(make([]byte, 1))
	return errors.Is(err, io.EOF) || (err != nil && !strings.Contains(err.Error(), "timeout"))
}

// The attack: connections that stay open and idle must not lock everyone else out. A new client
// gets an answer at once, and the connection that was idle the longest is the one that closes.
func TestIdleConnectionsCannotFillTheCap(t *testing.T) {
	t.Parallel()
	addr, idle := limitedWithIdle(t, serve.NewLimiter(serve.LimiterOptions{Max: 5}), ok)
	var conns []net.Conn
	var readers []*bufio.Reader
	for range 5 {
		c, r := keepAlive(t, addr)
		// The next connection opens only when this one is idle, so they are idle in this order.
		awaitIdle(t, idle)
		conns = append(conns, c)
		readers = append(readers, r)
	}
	// The newest idle connection is used once more, so the first one stays the longest idle.
	if status := request(t, conns[4], readers[4], ""); status != http.StatusOK {
		t.Fatalf("a held connection answered %d", status)
	}
	awaitIdle(t, idle)

	start := time.Now()
	sixth, sixthReader := keepAlive(t, addr)
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the sixth client waited %v", took)
	}
	if status := request(t, sixth, sixthReader, ""); status != http.StatusOK {
		t.Errorf("the sixth client got %d", status)
	}
	if !closed(conns[0]) {
		t.Error("the longest idle connection stayed open")
	}
	if closed(conns[4]) {
		t.Error("a recently used connection was closed instead of the longest idle one")
	}
}

// A connection that serves a request is never closed for a new one: with every place busy the new
// connection is refused at once and does not wait.
func TestBusyConnectionsAreNotClosedForANewOne(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	var started sync.WaitGroup
	started.Add(3)
	busy := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		started.Done()
		<-release
		_, _ = io.WriteString(w, "ok")
	})
	addr := limited(t, serve.NewLimiter(serve.LimiterOptions{Max: 3}), busy)
	var held []net.Conn
	for range 3 {
		c, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		_, _ = io.WriteString(c, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
		held = append(held, c)
	}
	started.Wait()
	extra, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = extra.Close() }()
	begin := time.Now()
	_, _ = io.WriteString(extra, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
	if !closed(extra) || time.Since(begin) > 2*time.Second {
		t.Error("the connection of a full, busy server was not refused at once")
	}
	close(release)
	for _, c := range held {
		_ = c.SetReadDeadline(time.Now().Add(3 * time.Second))
		line, err := bufio.NewReader(c).ReadString('\n')
		if err != nil || !strings.HasPrefix(line, "HTTP/1.1 200") {
			t.Errorf("a busy connection was cut: %q %v", line, err)
		}
	}
}

func TestOneAddressCannotHoldMoreThanItsShare(t *testing.T) {
	t.Parallel()
	addr := limited(t, serve.NewLimiter(serve.LimiterOptions{Max: 100, PerClient: 2}), ok)
	keepAlive(t, addr)
	keepAlive(t, addr)
	third, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = third.Close() }()
	_, _ = io.WriteString(third, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
	if !closed(third) {
		t.Error("a third connection of one address was served")
	}
}

func TestATrustedProxyIsExemptFromTheAddressLimit(t *testing.T) {
	t.Parallel()
	trusted := []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8")}
	addr := limited(t, serve.NewLimiter(serve.LimiterOptions{Max: 100, PerClient: 2, PerProxy: 50, Trusted: trusted}), ok)
	for range 5 {
		keepAlive(t, addr)
	}
}

// Behind a trusted proxy the limit applies to the forwarded address: at most perClient requests of
// one client run at once. A peer that is no trusted proxy cannot use the header.
func TestTheForwardedAddressIsLimitedOnlyBehindATrustedProxy(t *testing.T) {
	t.Parallel()
	release := make(chan struct{})
	entered := make(chan struct{}, 8)
	slow := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			entered <- struct{}{}
			<-release
		}
		_, _ = io.WriteString(w, "ok")
	})
	get := func(addr, path, forwarded string) int {
		conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", addr)
		if err != nil {
			return 0
		}
		defer func() { _ = conn.Close() }()
		_, _ = io.WriteString(conn, "GET "+path+" HTTP/1.1\r\nHost: x\r\nX-Forwarded-For: "+forwarded+"\r\nConnection: close\r\n\r\n")
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
		if err != nil {
			return 0
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	trusted := []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}
	addr := limited(t, serve.NewLimiter(serve.LimiterOptions{Max: 100, PerClient: 2, PerProxy: 50, Trusted: trusted}), slow)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); get(addr, "/slow", "10.0.0.1, 203.0.113.9") }()
	}
	<-entered
	<-entered
	if got := get(addr, "/", "10.0.0.1, 203.0.113.9"); got != http.StatusServiceUnavailable {
		t.Errorf("a third request of one forwarded address = %d, want 503", got)
	}
	if got := get(addr, "/", "198.51.100.7"); got != http.StatusOK {
		t.Errorf("another forwarded address = %d, want 200", got)
	}
	close(release)
	wg.Wait()

	// The same header from a peer that is not trusted counts for nothing.
	release2 := make(chan struct{})
	slow2 := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			entered <- struct{}{}
			<-release2
		}
		_, _ = io.WriteString(w, "ok")
	})
	addr2 := limited(t, serve.NewLimiter(serve.LimiterOptions{Max: 100, PerClient: 100}), slow2)
	for range 2 {
		wg.Add(1)
		go func() { defer wg.Done(); get(addr2, "/slow", "203.0.113.9") }()
	}
	<-entered
	<-entered
	if got := get(addr2, "/", "203.0.113.9"); got != http.StatusOK {
		t.Errorf("an untrusted peer was limited by a header it wrote: %d", got)
	}
	close(release2)
	wg.Wait()
}

func TestTheIdleTimeoutIsShort(t *testing.T) {
	t.Parallel()
	srv := serve.NewServer(":0", http.NotFoundHandler(), slog.New(slog.DiscardHandler))
	if srv.IdleTimeout <= 0 || srv.IdleTimeout > 15*time.Second {
		t.Errorf("IdleTimeout = %v, want a few seconds", srv.IdleTimeout)
	}
}
