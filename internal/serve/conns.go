// SPDX-License-Identifier: Apache-2.0

package serve

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
)

// Limiter bounds the open connections of a server in a way that a client cannot use to lock the
// others out:
//
//   - When the cap is reached, the connection that has been idle the longest is closed to make room
//     for the new one. A connection that is serving a request is never closed for that.
//   - One client address may hold only perClient connections. A peer that is a trusted proxy is
//     exempt from this count, because all its clients share its address. A request that comes
//     through a trusted proxy is limited by the forwarded address instead (see Requests).
type Limiter struct {
	max       int
	perClient int
	trusted   []netip.Prefix

	mu       sync.Mutex
	next     uint64
	conns    map[string]*trackedConn
	perAddr  map[netip.Addr]int
	inflight map[netip.Addr]int
}

// NewLimiter creates a limiter. A perClient of 0 turns the per-address limit off.
func NewLimiter(maxConns, perClient int, trusted []netip.Prefix) *Limiter {
	return &Limiter{
		max: maxConns, perClient: perClient, trusted: trusted,
		conns: map[string]*trackedConn{}, perAddr: map[netip.Addr]int{}, inflight: map[netip.Addr]int{},
	}
}

type trackedConn struct {
	net.Conn
	limiter   *Limiter
	key       string
	addr      netip.Addr
	exempt    bool
	evictable bool
	seq       uint64
	once      sync.Once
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
			if l.perAddr[c.addr]--; l.perAddr[c.addr] <= 0 {
				delete(l.perAddr, c.addr)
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
	for _, p := range l.trusted {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// admit registers a connection or reports that it is refused.
func (l *Limiter) admit(c net.Conn) net.Conn {
	addr := addrOf(c.RemoteAddr())
	tc := &trackedConn{Conn: c, limiter: l, key: c.RemoteAddr().String(), addr: addr, exempt: l.isTrusted(addr), evictable: true}
	var victim *trackedConn
	l.mu.Lock()
	if !tc.exempt && l.perClient > 0 && l.perAddr[addr] >= l.perClient {
		l.mu.Unlock()
		_ = c.Close()
		return nil
	}
	if len(l.conns) >= l.max {
		for _, other := range l.conns {
			if other.evictable && (victim == nil || other.seq < victim.seq) {
				victim = other
			}
		}
		if victim == nil {
			l.mu.Unlock()
			_ = c.Close()
			return nil
		}
		l.removeLocked(victim)
	}
	l.next++
	tc.seq = l.next
	l.conns[tc.key] = tc
	if !tc.exempt {
		l.perAddr[addr]++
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
	case http.StateNew, http.StateIdle:
		tc.evictable = true
		l.next++
		tc.seq = l.next
	case http.StateHijacked, http.StateClosed:
	}
}

// Requests limits the requests that come through a trusted proxy: at most perClient requests of one
// forwarded address run at once. The forwarded address is the last entry of X-Forwarded-For, which
// the trusted proxy wrote. A peer that is not a trusted proxy is limited by its connections, and a
// header that it sends is ignored.
func (l *Limiter) Requests(next http.Handler) http.Handler {
	if l.perClient <= 0 || len(l.trusted) == 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		peer := addrOf(stringAddr(r.RemoteAddr))
		client, ok := l.forwarded(peer, r.Header.Get("X-Forwarded-For"))
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		l.mu.Lock()
		if l.inflight[client] >= l.perClient {
			l.mu.Unlock()
			w.Header().Set("Retry-After", "1")
			http.Error(w, "too many requests", http.StatusServiceUnavailable)
			return
		}
		l.inflight[client]++
		l.mu.Unlock()
		defer func() {
			l.mu.Lock()
			if l.inflight[client]--; l.inflight[client] <= 0 {
				delete(l.inflight, client)
			}
			l.mu.Unlock()
		}()
		next.ServeHTTP(w, r)
	})
}

func (l *Limiter) forwarded(peer netip.Addr, header string) (netip.Addr, bool) {
	if !l.isTrusted(peer) || header == "" {
		return netip.Addr{}, false
	}
	parts := strings.Split(header, ",")
	ip, err := netip.ParseAddr(strings.TrimSpace(parts[len(parts)-1]))
	if err != nil {
		return netip.Addr{}, false
	}
	return ip.Unmap(), true
}

type stringAddr string

func (s stringAddr) Network() string { return "tcp" }
func (s stringAddr) String() string  { return string(s) }
