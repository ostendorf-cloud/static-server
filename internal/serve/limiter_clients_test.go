// SPDX-License-Identifier: Apache-2.0

package serve_test

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ostendorf-cloud/static-server/internal/serve"
)

// fakeConn is a connection with a chosen remote address that swallows what is written.
type fakeConn struct {
	net.Conn
	remote  net.Addr
	closed  atomic.Bool
	written atomic.Int64
}

func newFake(remote string) *fakeConn {
	a, _ := net.Pipe()
	return &fakeConn{Conn: a, remote: &net.TCPAddr{IP: net.ParseIP(remote), Port: 40000}}
}

func (c *fakeConn) RemoteAddr() net.Addr { return c.remote }
func (c *fakeConn) Close() error         { c.closed.Store(true); return c.Conn.Close() }
func (c *fakeConn) Write(b []byte) (int, error) {
	c.written.Add(int64(len(b)))
	return len(b), nil
}

type fakeListener struct {
	next chan *fakeConn
}

func (l fakeListener) Accept() (net.Conn, error) { return <-l.next, nil }
func (l fakeListener) Close() error              { return nil }
func (l fakeListener) Addr() net.Addr            { return &net.TCPAddr{} }

// accept offers a connection to the limiter and returns what Accept gave out, or nil when refused.
func accept(l *serve.Limiter, c *fakeConn) net.Conn {
	fl := fakeListener{next: make(chan *fakeConn, 1)}
	ln := l.Listener(fl)
	fl.next <- c
	got := make(chan net.Conn, 1)
	go func() { conn, _ := ln.Accept(); got <- conn }()
	select {
	case conn := <-got:
		return conn
	case <-time.After(200 * time.Millisecond):
		// The limiter refused and closed it, and Accept waits for the next one.
		return nil
	}
}

// An IPv6 client is a /64 network, an IPv4 client one address, and the mapped form is the plain one.
func TestAnIPv6ClientIsANetworkOfSixtyFourBits(t *testing.T) {
	t.Parallel()
	l := serve.NewLimiter(serve.LimiterOptions{Max: 100, PerClient: 2})
	for _, remote := range []string{"2001:db8:1:2::1", "2001:db8:1:2::2"} {
		if accept(l, newFake(remote)) == nil {
			t.Fatalf("%s was refused", remote)
		}
	}
	for _, remote := range []string{"2001:db8:1:2:ffff:ffff:ffff:ffff", "2001:db8:1:2::3"} {
		c := newFake(remote)
		if accept(l, c) != nil || !c.closed.Load() {
			t.Errorf("%s of the same /64 was served", remote)
		}
	}
	if accept(l, newFake("2001:db8:1:3::1")) == nil {
		t.Error("another /64 was refused")
	}
	// IPv4: one address is one client.
	for _, remote := range []string{"192.0.2.1", "192.0.2.1"} {
		if accept(l, newFake(remote)) == nil {
			t.Fatalf("%s was refused", remote)
		}
	}
	if c := newFake("::ffff:192.0.2.1"); accept(l, c) != nil || !c.closed.Load() {
		t.Error("the mapped form of an IPv4 client counted as another client")
	}
	if accept(l, newFake("192.0.2.2")) == nil {
		t.Error("another IPv4 address was refused")
	}
}

// Responses under the slow rate cannot hold the port: when it is full, the slowest one closes.
func TestSlowResponsesMakeRoomWhenThePortIsFull(t *testing.T) {
	t.Parallel()
	now := time.Unix(1000, 0)
	l := serve.NewLimiter(serve.LimiterOptions{
		Max: 4, SlowRate: 100, SlowGrace: 5 * time.Second, Now: func() time.Time { return now },
	})
	remotes := []string{"192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4"}
	var raw []*fakeConn
	var conns []net.Conn
	for _, r := range remotes {
		c := newFake(r)
		tc := accept(l, c)
		if tc == nil {
			t.Fatalf("%s was refused", r)
		}
		raw, conns = append(raw, c), append(conns, tc)
		l.ConnState(tc, http.StateActive)
	}
	// Ten seconds later: A sent 10 bytes, B 20, C and D 10000.
	for i, n := range []int{10, 20, 10000, 10000} {
		_, _ = conns[i].Write(make([]byte, n))
	}
	now = now.Add(10 * time.Second)
	if accept(l, newFake("192.0.2.9")) == nil {
		t.Fatal("a new connection was refused although slow responses hold slots")
	}
	if !raw[0].closed.Load() {
		t.Error("the slowest response stayed open")
	}
	for i := 1; i < 4; i++ {
		if raw[i].closed.Load() {
			t.Errorf("connection %d was closed: it was not the slowest", i)
		}
	}
}

// Slow responses may hold only their share of the slots, also when the port is not full.
func TestSlowResponsesHoldOnlyTheirShare(t *testing.T) {
	t.Parallel()
	now := time.Unix(1000, 0)
	l := serve.NewLimiter(serve.LimiterOptions{
		Max: 10, SlowRate: 100, SlowShare: 20, SlowGrace: 5 * time.Second, Now: func() time.Time { return now },
	})
	var raw []*fakeConn
	for i, r := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.3"} {
		c := newFake(r)
		tc := accept(l, c)
		l.ConnState(tc, http.StateActive)
		_, _ = tc.Write(make([]byte, 10*(i+1)))
		raw = append(raw, c)
	}
	now = now.Add(10 * time.Second)
	// Three slow responses are 30 percent of ten slots. The share is 20 percent, so the next
	// connection takes the place of the slowest.
	if accept(l, newFake("192.0.2.9")) == nil {
		t.Fatal("a new connection was refused")
	}
	if !raw[0].closed.Load() || raw[1].closed.Load() || raw[2].closed.Load() {
		t.Errorf("closed: %v %v %v, want only the slowest", raw[0].closed.Load(), raw[1].closed.Load(), raw[2].closed.Load())
	}
}

func TestAResponseThatIsFastEnoughIsNeverClosedForANewOne(t *testing.T) {
	t.Parallel()
	now := time.Unix(1000, 0)
	l := serve.NewLimiter(serve.LimiterOptions{
		Max: 2, SlowRate: 100, SlowGrace: 5 * time.Second, Now: func() time.Time { return now },
	})
	var raw []*fakeConn
	for _, r := range []string{"192.0.2.1", "192.0.2.2"} {
		c := newFake(r)
		tc := accept(l, c)
		l.ConnState(tc, http.StateActive)
		_, _ = tc.Write(make([]byte, 100000))
		raw = append(raw, c)
	}
	now = now.Add(10 * time.Second)
	if accept(l, newFake("192.0.2.9")) != nil {
		t.Error("a busy, healthy connection was closed for a new one")
	}
	if raw[0].closed.Load() || raw[1].closed.Load() {
		t.Error("a healthy response was cut")
	}
}

// addForwarded adds one X-Forwarded-For line for each line of the text, and none for an empty text.
func addForwarded(req *http.Request, forwarded string) {
	if forwarded == "" {
		return
	}
	for line := range strings.SplitSeq(forwarded, "\n") {
		req.Header.Add("X-Forwarded-For", line)
	}
}

// forward runs requests through a trusted proxy and reports the status of the last one while the others still run.
func forwardedStatus(t *testing.T, l *serve.Limiter, forwarded []string, last string) int {
	t.Helper()
	release := make(chan struct{})
	entered := make(chan struct{}, len(forwarded))
	h := l.Requests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/hold" {
			entered <- struct{}{}
			<-release
		}
		_, _ = io.WriteString(w, "ok")
	}))
	var wg sync.WaitGroup
	for _, f := range forwarded {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/hold", nil)
			req.RemoteAddr = "192.0.2.10:5555"
			addForwarded(req, f)
			h.ServeHTTP(httptest.NewRecorder(), req)
		}()
	}
	for range forwarded {
		<-entered
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
	req.RemoteAddr = "192.0.2.10:5556"
	addForwarded(req, last)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	close(release)
	wg.Wait()
	return rec.Code
}

func trustedLimiter(perClient, perProxy int) *serve.Limiter {
	return serve.NewLimiter(serve.LimiterOptions{
		Max: 100, PerClient: perClient, PerProxy: perProxy, Trusted: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")},
	})
}

// The forms of one address are one client: mapped, with a zone, and inside one /64.
func TestFormsOfOneAddressAreOneForwardedClient(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		held []string
		last string
		want int
	}{
		{"mapped and plain IPv4", []string{"203.0.113.9", "::ffff:203.0.113.9"}, "203.0.113.9", http.StatusServiceUnavailable},
		{"plain then mapped", []string{"203.0.113.9", "203.0.113.9"}, "::ffff:203.0.113.9", http.StatusServiceUnavailable},
		{"zone and plain IPv6", []string{"fe80::1", "fe80::1%eth0"}, "fe80::1%wlan0", http.StatusServiceUnavailable},
		{"one /64", []string{"2001:db8:1:2::1", "2001:db8:1:2::2"}, "2001:db8:1:2:aaaa::3", http.StatusServiceUnavailable},
		{"another /64", []string{"2001:db8:1:2::1", "2001:db8:1:2::2"}, "2001:db8:1:3::1", http.StatusOK},
		{"another IPv4 address", []string{"203.0.113.9", "203.0.113.9"}, "203.0.113.10", http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := forwardedStatus(t, trustedLimiter(2, 50), tt.held, tt.last); got != tt.want {
				t.Errorf("status %d, want %d", got, tt.want)
			}
		})
	}
}

// Without a usable header the requests count for the proxy itself, with a higher limit.
func TestWithoutAForwardedAddressTheProxyHasItsOwnHigherLimit(t *testing.T) {
	t.Parallel()
	for _, header := range []string{"", "not an address", "203.0.113.9, nonsense"} {
		held := []string{header, header, header}
		if got := forwardedStatus(t, trustedLimiter(2, 4), held, header); got != http.StatusOK {
			t.Errorf("header %q: the fourth request = %d, want 200 (the limit of the proxy is 4)", header, got)
		}
		held = append(held, header)
		if got := forwardedStatus(t, trustedLimiter(2, 4), held, header); got != http.StatusServiceUnavailable {
			t.Errorf("header %q: the fifth request = %d, want 503", header, got)
		}
	}
}

// A proxy may add its own header line below the line of the client. The last entry of all lines
// counts, and never an earlier one, which the client may have written.
func TestTheLastEntryOfAllForwardedLinesCounts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		held string
		last string
		want int
	}{
		{"another first line, the same last line", "198.51.100.1\n203.0.113.9", "198.51.100.2\n203.0.113.9", http.StatusServiceUnavailable},
		{"the same first line, another last line", "198.51.100.1\n203.0.113.9", "198.51.100.1\n203.0.113.10", http.StatusOK},
		{"one line and two lines", "198.51.100.1, 203.0.113.9", "198.51.100.1\n198.51.100.2, 203.0.113.9", http.StatusServiceUnavailable},
		{"an empty last line counts for the proxy", "203.0.113.9\n", "203.0.113.9\n", http.StatusOK},
		{"a last line without an address counts for the proxy", "203.0.113.9\nnonsense", "203.0.113.9\nnonsense", http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := forwardedStatus(t, trustedLimiter(1, 50), []string{tt.held}, tt.last); got != tt.want {
				t.Errorf("status %d, want %d", got, tt.want)
			}
		})
	}
}
