// SPDX-License-Identifier: Apache-2.0

// Package health is the container health check: the server asks itself. The
// image has no shell and no curl, so the binary has the command. This is the
// only package that makes an HTTP call, and it calls the loopback address of
// its own listener.
package health

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/ostendorf-cloud/static-server/internal/serve"
)

// Check calls /healthz of the server that listens on listenAddr. With useTLS it
// speaks TLS and does not verify the certificate: the address is the loopback
// of the container, and a certificate is issued for a public name.
func Check(ctx context.Context, listenAddr string, useTLS bool) error {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return fmt.Errorf("parse listen address: %w", err)
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	scheme := "http"
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if useTLS {
		scheme = "https"
		client.Transport = &http.Transport{
			//nolint:gosec // Loopback call to the own listener; the certificate is for a public name.
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS13},
		}
	}

	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, scheme+"://"+net.JoinHostPort(host, port)+serve.HealthPath, nil)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("call %s: %w", serve.HealthPath, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %d", serve.HealthPath, resp.StatusCode)
	}
	return nil
}
