// SPDX-License-Identifier: Apache-2.0

package metrics_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/static-server/internal/metrics"
)

func TestScrape(t *testing.T) {
	t.Parallel()
	m := metrics.New()
	m.Observe(metrics.KindIndex, 200, 5*time.Millisecond)
	m.Observe(metrics.KindNotFound, 404, time.Millisecond)

	rec := httptest.NewRecorder()
	m.Mux().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", nil))
	body := rec.Body.String()
	for _, want := range []string{
		`static_server_http_requests_total{kind="index",status="200"} 1`,
		`static_server_http_requests_total{kind="not_found",status="404"} 1`,
		"static_server_http_request_duration_seconds_bucket",
		"go_goroutines",
		"# TYPE static_server_http_requests_total counter",
		"# TYPE static_server_http_request_duration_seconds histogram",
		`static_server_http_request_duration_seconds_bucket{kind="index",le="+Inf"} 1`,
		`static_server_http_request_duration_seconds_count{kind="index"} 1`,
		`static_server_http_request_duration_seconds_bucket{kind="index",le="0.01"} 1`,
		`static_server_http_request_duration_seconds_bucket{kind="index",le="0.005"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the scrape lacks %q", want)
		}
	}
}

func TestOnlyMetricsIsServed(t *testing.T) {
	t.Parallel()
	mux := metrics.New().Mux()
	for _, tt := range []struct {
		method, path string
		want         int
	}{
		{http.MethodGet, "/", http.StatusNotFound},
		{http.MethodGet, "/healthz", http.StatusNotFound},
		{http.MethodPost, "/metrics", http.StatusMethodNotAllowed},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), tt.method, tt.path, nil))
		if rec.Code != tt.want {
			t.Errorf("%s %s = %d, want %d", tt.method, tt.path, rec.Code, tt.want)
		}
	}
}
