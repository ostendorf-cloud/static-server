// SPDX-License-Identifier: Apache-2.0

package serve

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// LimiterOptions sets the limits of a Limiter.
type LimiterOptions struct {
	// Max is the number of open connections.
	Max int
	// PerClient is how many connections one client holds, and how many requests of one forwarded
	// address run at once. An IPv4 client is one address and an IPv6 client is one /64 network. 0
	// turns the limit off.
	PerClient int
	// PerProxy is how many requests run at once for a trusted proxy that sends no usable
	// X-Forwarded-For. It is higher than PerClient, because the proxy speaks for many clients.
	PerProxy int
	// Trusted lists the proxies in front of the server.
	Trusted []netip.Prefix
	// SlowRate is the rate in bytes per second under which a response counts as slow once it has run
	// for SlowGrace. 0 turns the handling of slow responses off.
	SlowRate int
	// SlowShare is the percent of the slots that slow responses may hold.
	SlowShare int
	// SlowGrace is how long a response runs before its rate counts.
	SlowGrace time.Duration
	// Now is the clock. The default is time.Now.
	Now func() time.Time
}

// DefaultSlowGrace is how long a response runs before it can count as slow.
const DefaultSlowGrace = 5 * time.Second

// Limiter bounds the open connections of a server in a way that a client cannot use to lock the
// others out:
//
//   - When the cap is reached, the connection that has been idle the longest is closed to make room
//     for the new one. When none is idle, the slowest response under SlowRate is closed. A response
//     that is not slow is never closed for that.
//   - Slow responses may hold only SlowShare percent of the slots. A further slow response makes room
//     by closing the slowest one, whether the port is full or not.
//   - One client address (an IPv6 client is one /64 network) may hold only PerClient connections. A
//     peer that is a trusted proxy is exempt from this count, because all its clients share its
//     address. A request through a trusted proxy is limited by the forwarded address instead, and by
//     the address of the proxy when the header is missing or invalid (see Requests).
//
// A server without a proxy in front cannot stop an attack from many addresses. See the security model.
type Limiter struct {
	o LimiterOptions

	mu       sync.Mutex
	next     uint64
	conns    map[string]*trackedConn
	perAddr  map[netip.Addr]int
	inflight map[inflightKey]int
}

type inflightKey struct {
	addr  netip.Addr
	proxy bool
}

// NewLimiter creates a limiter.
func NewLimiter(o LimiterOptions) *Limiter {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.SlowGrace == 0 {
		o.SlowGrace = DefaultSlowGrace
	}
	return &Limiter{
		o: o, conns: map[string]*trackedConn{}, perAddr: map[netip.Addr]int{}, inflight: map[inflightKey]int{},
	}
}

// clientOf names the client of an address: the address of an IPv4 client, the /64 network of an
// IPv6 client. A mapped IPv4 address is its IPv4 form, and a zone is dropped.
func clientOf(a netip.Addr) netip.Addr {
	a = a.WithZone("").Unmap()
	if a.Is6() {
		if p, err := a.Prefix(64); err == nil {
			return p.Addr()
		}
	}
	return a
}

type trackedConn struct {
	net.Conn
	limiter   *Limiter
	key       string
	client    netip.Addr
	exempt    bool
	evictable bool
	seq       uint64
	once      sync.Once
	// written counts the bytes sent. activeSince and startBytes mark the start of the response in progress.
	written     atomic.Int64
	activeSince time.Time
	startBytes  int64
	active      bool
}

// Write counts what it sends, so the rate of a response is known.
func (c *trackedConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.written.Add(int64(n))
	return n, err
}

// Close closes the connection and gives its place back.
func (c *trackedConn) Close() error {
	c.once.Do(func() {
		c.limiter.mu.Lock()
		c.limiter.removeLocked(c)
		c.limiter.mu.Unlock()
	})
	return c.Conn.Close()
}

func (l *Limiter) removeLocked(c *trackedConn) {
	if l.conns[c.key] == c {
		delete(l.conns, c.key)
		if !c.exempt {
			if l.perAddr[c.client]--; l.perAddr[c.client] <= 0 {
				delete(l.perAddr, c.client)
			}
		}
	}
}

func addrOf(a net.Addr) netip.Addr {
	if tcp, ok := a.(*net.TCPAddr); ok {
		if ip, ok := netip.AddrFromSlice(tcp.IP); ok {
			return ip.Unmap()
		}
	}
	if ap, err := netip.ParseAddrPort(a.String()); err == nil {
		return ap.Addr().Unmap()
	}
	return netip.Addr{}
}

func (l *Limiter) isTrusted(a netip.Addr) bool {
	a = a.WithZone("").Unmap()
	for _, p := range l.o.Trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// rate is the average rate of the response in progress in bytes per second, and whether it has run long enough to count.
func (c *trackedConn) rate(now time.Time, grace time.Duration) (float64, bool) {
	if !c.active {
		return 0, false
	}
	elapsed := now.Sub(c.activeSince)
	if elapsed < grace {
		return 0, false
	}
	return float64(c.written.Load()-c.startBytes) / elapsed.Seconds(), true
}

// slowest returns the slow response with the lowest rate, and how many slow responses there are.
func (l *Limiter) slowest(now time.Time) (*trackedConn, int) {
	if l.o.SlowRate <= 0 {
		return nil, 0
	}
	var victim *trackedConn
	best, count := float64(l.o.SlowRate), 0
	for _, c := range l.conns {
		if r, ok := c.rate(now, l.o.SlowGrace); ok && r < float64(l.o.SlowRate) {
			count++
			if r < best || victim == nil {
				victim, best = c, r
			}
		}
	}
	return victim, count
}

// admit registers a connection or reports that it is refused.
func (l *Limiter) admit(c net.Conn) net.Conn {
	addr := addrOf(c.RemoteAddr())
	tc := &trackedConn{
		Conn: c, limiter: l, key: c.RemoteAddr().String(), client: clientOf(addr), exempt: l.isTrusted(addr), evictable: true,
	}
	var victim *trackedConn
	l.mu.Lock()
	if !tc.exempt && l.o.PerClient > 0 && l.perAddr[tc.client] >= l.o.PerClient {
		l.mu.Unlock()
		_ = c.Close()
		return nil
	}
	now := l.o.Now()
	slow, slowCount := l.slowest(now)
	full := len(l.conns) >= l.o.Max
	overShare := l.o.SlowShare > 0 && slowCount*100 >= l.o.SlowShare*l.o.Max && slowCount > 0
	switch {
	case full:
		for _, other := range l.conns {
			if other.evictable && (victim == nil || other.seq < victim.seq) {
				victim = other
			}
		}
		if victim == nil {
			victim = slow
		}
		if victim == nil {
			l.mu.Unlock()
			_ = c.Close()
			return nil
		}
	case overShare:
		victim = slow
	}
	if victim != nil {
		l.removeLocked(victim)
	}
	l.next++
	tc.seq = l.next
	l.conns[tc.key] = tc
	if !tc.exempt {
		l.perAddr[tc.client]++
	}
	l.mu.Unlock()
	if victim != nil {
		victim.once.Do(func() {})
		_ = victim.Conn.Close()
	}
	return tc
}

type limitedListener struct {
	net.Listener
	limiter *Limiter
}

func (ll limitedListener) Accept() (net.Conn, error) {
	for {
		c, err := ll.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if tc := ll.limiter.admit(c); tc != nil {
			return tc, nil
		}
	}
}

// Listener returns a listener that admits connections through the limiter.
func (l *Limiter) Listener(ln net.Listener) net.Listener { return limitedListener{ln, l} }

// ConnState is the hook of http.Server. A connection that waits for a request or between requests
// can be closed to make room. One that serves a request cannot.
func (l *Limiter) ConnState(c net.Conn, state http.ConnState) {
	l.mu.Lock()
	defer l.mu.Unlock()
	tc := l.conns[c.RemoteAddr().String()]
	if tc == nil {
		return
	}
	switch state {
	case http.StateActive:
		tc.evictable = false
		tc.active, tc.activeSince, tc.startBytes = true, l.o.Now(), tc.written.Load()
	case http.StateNew, http.StateIdle:
		tc.active = false
		tc.evictable = true
		l.next++
		tc.seq = l.next
	case http.StateHijacked, http.StateClosed:
	}
}

// Requests limits the requests that come through a trusted proxy: at most PerClient requests of
// one forwarded address run at once. The forwarded address is the last entry of all
// X-Forwarded-For lines, which the trusted proxy must have written: a proxy has to append the
// address of its client, in the same line or in a new line below it, or overwrite the header, and
// never pass a header of the client through. When the header is missing or its last entry is no
// address, the requests count for the proxy itself, with the higher limit PerProxy. A peer that is
// not a trusted proxy is limited by its connections, and a header that it sends is ignored.
func (l *Limiter) Requests(next http.Handler) http.Handler {
	if l.o.PerClient <= 0 || len(l.o.Trusted) == 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer := addrOf(stringAddr(r.RemoteAddr))
		key, limit, ok := l.forwarded(peer, strings.Join(r.Header.Values("X-Forwarded-For"), ","))
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		l.mu.Lock()
		if limit > 0 && l.inflight[key] >= limit {
			l.mu.Unlock()
			w.Header().Set("Retry-After", "1")
			http.Error(w, "too many requests", http.StatusServiceUnavailable)
			return
		}
		l.inflight[key]++
		l.mu.Unlock()
		defer func() {
			l.mu.Lock()
			if l.inflight[key]--; l.inflight[key] <= 0 {
				delete(l.inflight, key)
			}
			l.mu.Unlock()
		}()
		next.ServeHTTP(w, r)
	})
}

// forwarded names what a request counts for. It reports false for a peer that is no trusted proxy.
func (l *Limiter) forwarded(peer netip.Addr, header string) (inflightKey, int, bool) {
	if !l.isTrusted(peer) {
		return inflightKey{}, 0, false
	}
	if header != "" {
		parts := strings.Split(header, ",")
		if ip, err := netip.ParseAddr(strings.TrimSpace(parts[len(parts)-1])); err == nil {
			return inflightKey{addr: clientOf(ip)}, l.o.PerClient, true
		}
	}
	return inflightKey{addr: clientOf(peer), proxy: true}, l.o.PerProxy, true
}

type stringAddr string

func (s stringAddr) Network() string { return "tcp" }
func (s stringAddr) String() string  { return string(s) }
