// SPDX-License-Identifier: Apache-2.0

// Package metrics holds the Prometheus metrics of the server and the server of
// the metrics port. The port is off unless an operator sets an address.
package metrics

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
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

// Metrics holds the metrics of the server and their registry.
type Metrics struct {
	registry *prometheus.Registry
	requests *prometheus.CounterVec
	duration *prometheus.HistogramVec
}

// New creates the registry with the HTTP metrics and the Go and process collectors.
func New() *Metrics {
	m := &Metrics{
		registry: prometheus.NewRegistry(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "static_server_http_requests_total",
			Help: "HTTP requests by kind of path and status.",
		}, []string{"kind", "status"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "static_server_http_request_duration_seconds",
			Help:    "Duration of HTTP requests by kind of path.",
			Buckets: prometheus.DefBuckets,
		}, []string{"kind"}),
	}
	m.registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		m.requests,
		m.duration,
	)
	return m
}

// Observe counts one request.
func (m *Metrics) Observe(kind string, status int, d time.Duration) {
	m.requests.WithLabelValues(kind, strconv.Itoa(status)).Inc()
	m.duration.WithLabelValues(kind).Observe(d.Seconds())
}

// Handler serves the metrics in the Prometheus text format.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
}

// Mux returns the handler of the metrics port: /metrics and nothing else.
func (m *Metrics) Mux() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", m.Handler())
	return mux
}
