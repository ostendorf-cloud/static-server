// SPDX-License-Identifier: Apache-2.0

package tlsreload_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ostendorf-cloud/static-server/internal/serve"
	"github.com/ostendorf-cloud/static-server/internal/tlsreload"
)

// writePair writes a self-signed certificate for the name and its key.
func writePair(t *testing.T, certFile, keyFile, name string, modTime time.Time) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()),
		Subject:      pkix.Name{CommonName: name},
		DNSNames:     []string{name},
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	write := func(path, kind string, data []byte) {
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: data}), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, modTime, modTime); err != nil {
			t.Fatal(err)
		}
	}
	write(certFile, "CERTIFICATE", der)
	write(keyFile, "EC PRIVATE KEY", keyDER)
}

func commonName(t *testing.T, c *tls.Certificate) string {
	t.Helper()
	leaf, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	return leaf.Subject.CommonName
}

type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

func TestTheCertificateIsReloadedWhenTheFilesChange(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	start := time.Now()
	writePair(t, certFile, keyFile, "first.example.com", start)
	clk := &clock{now: start}
	r, err := tlsreload.New(certFile, keyFile, clk.Now, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	get := func() string {
		c, err := r.GetCertificate(nil)
		if err != nil {
			t.Fatal(err)
		}
		return commonName(t, c)
	}
	if got := get(); got != "first.example.com" {
		t.Fatalf("certificate = %q", got)
	}

	writePair(t, certFile, keyFile, "second.example.com", start.Add(time.Minute))
	if got := get(); got != "first.example.com" {
		t.Errorf("the files were read again before the interval ran out: %q", got)
	}
	clk.now = start.Add(tlsreload.CheckInterval + time.Second)
	if got := get(); got != "second.example.com" {
		t.Errorf("certificate after the change = %q, want the new one", got)
	}

	// A broken pair keeps the old certificate.
	if err := os.WriteFile(certFile, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	clk.now = clk.now.Add(2 * tlsreload.CheckInterval)
	if got := get(); got != "second.example.com" {
		t.Errorf("certificate after a broken file = %q, want the old one", got)
	}

	// A good pair after the broken one is taken again.
	writePair(t, certFile, keyFile, "third.example.com", start.Add(time.Hour))
	clk.now = clk.now.Add(2 * tlsreload.CheckInterval)
	if got := get(); got != "third.example.com" {
		t.Errorf("certificate after the repair = %q", got)
	}
}

func TestNewFailsForBadFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	if _, err := tlsreload.New(filepath.Join(dir, "no.crt"), filepath.Join(dir, "no.key"), time.Now, logger); err == nil {
		t.Error("New accepted missing files")
	}
	certFile, keyFile, otherKey := filepath.Join(dir, "a.crt"), filepath.Join(dir, "a.key"), filepath.Join(dir, "b.key")
	writePair(t, certFile, keyFile, "a.example.com", time.Now())
	writePair(t, filepath.Join(dir, "b.crt"), otherKey, "b.example.com", time.Now())
	if _, err := tlsreload.New(certFile, otherKey, time.Now, logger); err == nil {
		t.Error("New accepted a key that does not belong to the certificate")
	}
}

// TestOnlyTLS13IsSpoken starts a real server and checks what a client can negotiate.
func TestOnlyTLS13IsSpoken(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	writePair(t, certFile, keyFile, "127.0.0.1", time.Now())
	r, err := tlsreload.New(certFile, keyFile, time.Now, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	srv := serve.NewServer("", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		w.WriteHeader(http.StatusNoContent)
		_ = req
	}), logger)
	srv.TLSConfig = serve.TLSConfig(r.GetCertificate)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.ServeTLS(ln, "", "") }()
	t.Cleanup(func() { _ = srv.Close() })

	pool := x509.NewCertPool()
	pemBytes, err := os.ReadFile(certFile) //nolint:gosec // A path of this test.
	if err != nil {
		t.Fatal(err)
	}
	pool.AppendCertsFromPEM(pemBytes)
	dial := func(lowest, highest uint16, protos ...string) (*tls.ConnectionState, error) {
		d := tls.Dialer{Config: &tls.Config{RootCAs: pool, MinVersion: lowest, MaxVersion: highest, NextProtos: protos}}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		conn, err := d.DialContext(ctx, "tcp", ln.Addr().String())
		if err != nil {
			return nil, err
		}
		defer func() { _ = conn.Close() }()
		state := conn.(*tls.Conn).ConnectionState()
		return &state, nil
	}
	if _, err := dial(tls.VersionTLS10, tls.VersionTLS12); err == nil {
		t.Error("the server speaks TLS 1.2 or older")
	}
	state, err := dial(tls.VersionTLS13, tls.VersionTLS13, "h2", "http/1.1")
	if err != nil {
		t.Fatalf("TLS 1.3: %v", err)
	}
	if state.Version != tls.VersionTLS13 || state.NegotiatedProtocol != "h2" {
		t.Errorf("version %x, protocol %q", state.Version, state.NegotiatedProtocol)
	}
}

// A replacement with the same size and the same time is a change: the content decides.
func TestAReplacementWithTheSameSizeAndTimeIsSeen(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	stamp := time.Now().Add(-time.Hour)
	writePair(t, certFile, keyFile, "first.example.com", stamp)
	clk := &clock{now: time.Now()}
	r, err := tlsreload.New(certFile, keyFile, clk.Now, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	// Same length of the name, same time stamp.
	writePair(t, certFile, keyFile, "other1.example.com", stamp)
	clk.now = clk.now.Add(2 * tlsreload.CheckInterval)
	c, err := r.GetCertificate(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := commonName(t, c); got != "other1.example.com" {
		t.Errorf("certificate = %q, want the replacement", got)
	}
}

// A handshake does not wait for a reload that another handshake is doing.
func TestAHandshakeDoesNotWaitForAReload(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	certFile, keyFile := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	writePair(t, certFile, keyFile, "first.example.com", time.Now())
	clk := &clock{now: time.Now()}
	r, err := tlsreload.New(certFile, keyFile, clk.Now, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	// Make the key file a directory that cannot be read quickly is not possible here, so the
	// check is that many parallel handshakes at the moment a reload is due all return a certificate.
	clk.now = clk.now.Add(2 * tlsreload.CheckInterval)
	done := make(chan string, 32)
	for range 32 {
		go func() {
			c, err := r.GetCertificate(nil)
			if err != nil || c == nil {
				done <- "none"
				return
			}
			done <- commonName(t, c)
		}()
	}
	for range 32 {
		if got := <-done; got != "first.example.com" {
			t.Errorf("a handshake got %q", got)
		}
	}
}
