// SPDX-License-Identifier: Apache-2.0

// Package metrics holds the metrics of the server in the Prometheus text format and the handler
// of the metrics port. The port is off unless an operator sets an address. The set of metrics is
// fixed and small, so the format is written here and no client library is needed.
package metrics

import (
	"fmt"
	"io"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The kinds of path a request is counted under. The set is fixed, so the
// label stays bounded.
const (
	KindIndex    = "index"
	KindAsset    = "asset"
	KindConfig   = "config"
	KindHealth   = "health"
	KindNotFound = "not_found"
)

// buckets are the upper bounds of the duration histogram, in seconds.
var buckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

type requestKey struct {
	kind   string
	status int
}

type histogram struct {
	counts []uint64
	sum    float64
	total  uint64
}

// Metrics counts the requests of the server.
type Metrics struct {
	started time.Time

	mu        sync.Mutex
	requests  map[requestKey]uint64
	durations map[string]*histogram
}

// New creates the metrics.
func New() *Metrics {
	return &Metrics{
		started:   time.Now(),
		requests:  map[requestKey]uint64{},
		durations: map[string]*histogram{},
	}
}

// Observe counts one request.
func (m *Metrics) Observe(kind string, status int, d time.Duration) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests[requestKey{kind, status}]++
	h := m.durations[kind]
	if h == nil {
		h = &histogram{counts: make([]uint64, len(buckets))}
		m.durations[kind] = h
	}
	seconds := d.Seconds()
	for i, bound := range buckets {
		if seconds <= bound {
			h.counts[i]++
		}
	}
	h.sum += seconds
	h.total++
}

// write renders every metric in the text format of Prometheus.
func (m *Metrics) write(w io.Writer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	_, _ = fmt.Fprintf(w, "# HELP go_goroutines Number of goroutines.\n# TYPE go_goroutines gauge\ngo_goroutines %d\n", runtime.NumGoroutine())
	_, _ = fmt.Fprintf(w, "# HELP go_memstats_alloc_bytes Bytes of allocated heap objects.\n# TYPE go_memstats_alloc_bytes gauge\ngo_memstats_alloc_bytes %d\n", mem.Alloc)
	_, _ = fmt.Fprintf(w, "# HELP process_start_time_seconds Start time of the process in seconds since the epoch.\n# TYPE process_start_time_seconds gauge\nprocess_start_time_seconds %d\n", m.started.Unix())

	_, _ = io.WriteString(w, "# HELP static_server_http_requests_total HTTP requests by kind of path and status.\n# TYPE static_server_http_requests_total counter\n")
	keys := make([]requestKey, 0, len(m.requests))
	for k := range m.requests {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b requestKey) int {
		if a.kind != b.kind {
			return strings.Compare(a.kind, b.kind)
		}
		return a.status - b.status
	})
	for _, k := range keys {
		_, _ = fmt.Fprintf(w, "static_server_http_requests_total{kind=%q,status=%q} %d\n", k.kind, strconv.Itoa(k.status), m.requests[k])
	}

	_, _ = io.WriteString(w, "# HELP static_server_http_request_duration_seconds Duration of HTTP requests by kind of path.\n# TYPE static_server_http_request_duration_seconds histogram\n")
	kinds := make([]string, 0, len(m.durations))
	for kind := range m.durations {
		kinds = append(kinds, kind)
	}
	slices.Sort(kinds)
	for _, kind := range kinds {
		h := m.durations[kind]
		for i, bound := range buckets {
			_, _ = fmt.Fprintf(w, "static_server_http_request_duration_seconds_bucket{kind=%q,le=%q} %d\n", kind, strconv.FormatFloat(bound, 'g', -1, 64), h.counts[i])
		}
		_, _ = fmt.Fprintf(w, "static_server_http_request_duration_seconds_bucket{kind=%q,le=\"+Inf\"} %d\n", kind, h.total)
		_, _ = fmt.Fprintf(w, "static_server_http_request_duration_seconds_sum{kind=%q} %s\n", kind, strconv.FormatFloat(h.sum, 'g', -1, 64))
		_, _ = fmt.Fprintf(w, "static_server_http_request_duration_seconds_count{kind=%q} %d\n", kind, h.total)
	}
}

// Handler serves the metrics in the Prometheus text format.
func (m *Metrics) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		m.write(w)
	})
}

// Mux returns the handler of the metrics port: /metrics and nothing else.
func (m *Metrics) Mux() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", m.Handler())
	return mux
}
