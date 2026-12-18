// SPDX-License-Identifier: Apache-2.0

// Package tlsreload serves a TLS certificate from files and loads it again
// when the files change, without a restart. An orchestrator renews a
// certificate by replacing the files, so the server must pick them up.
package tlsreload

import (
	"crypto/sha256"
	"crypto/tls"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// CheckInterval is how often at most the server looks at the files.
const CheckInterval = 10 * time.Second

// Reloader holds the current certificate and loads a new one when the files change.
type Reloader struct {
	certFile, keyFile string
	now               func() time.Time
	logger            *slog.Logger

	current atomic.Pointer[tls.Certificate]
	// reading is held while the files are read. A handshake that finds it taken uses the
	// current certificate and does not wait.
	reading sync.Mutex
	// clock guards the hash of the files at the last load and the time of the last look.
	clock   sync.Mutex
	digest  [sha256.Size]byte
	checked time.Time
}

// New loads the certificate once. It fails when the files are missing or do not
// form a pair, so a wrong path stops the start. now is the clock.
func New(certFile, keyFile string, now func() time.Time, logger *slog.Logger) (*Reloader, error) {
	r := &Reloader{certFile: certFile, keyFile: keyFile, now: now, logger: logger}
	if _, err := r.load(); err != nil {
		return nil, err
	}
	r.checked = now()
	return r, nil
}

// read returns the content of both files and its hash. The hash is of the content, not of the
// modification time, so a replacement that keeps size and time is seen too.
func (r *Reloader) read() (cert, key []byte, sum [sha256.Size]byte, err error) {
	if cert, err = os.ReadFile(r.certFile); err != nil {
		return nil, nil, sum, fmt.Errorf("read the certificate: %w", err)
	}
	if key, err = os.ReadFile(r.keyFile); err != nil {
		return nil, nil, sum, fmt.Errorf("read the key: %w", err)
	}
	h := sha256.New()
	_, _ = h.Write(cert)
	_, _ = h.Write([]byte{0})
	_, _ = h.Write(key)
	copy(sum[:], h.Sum(nil))
	return cert, key, sum, nil
}

// load reads the files and, when the content differs from the loaded one, parses and takes it.
func (r *Reloader) load() (changed bool, err error) {
	cert, key, sum, err := r.read()
	if err != nil {
		return false, err
	}
	r.clock.Lock()
	same := r.current.Load() != nil && sum == r.digest
	r.digest = sum // A broken content is not parsed again until the files change once more.
	r.clock.Unlock()
	if same {
		return false, nil
	}
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		return false, fmt.Errorf("load the certificate and the key: %w", err)
	}
	r.current.Store(&pair)
	return true, nil
}

// due reports whether the files are to be looked at, and notes the time of the look.
func (r *Reloader) due() bool {
	r.clock.Lock()
	defer r.clock.Unlock()
	if now := r.now(); now.Sub(r.checked) >= CheckInterval {
		r.checked = now
		return true
	}
	return false
}

// GetCertificate is the callback of tls.Config. Every CheckInterval one handshake looks at the
// files, and the others use the current certificate without waiting. A broken new pair is logged
// and the old certificate stays, so a half written file never takes the server down.
func (r *Reloader) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	if r.due() && r.reading.TryLock() {
		changed, err := r.load()
		r.reading.Unlock()
		switch {
		case err != nil:
			r.logger.Error("reload the certificate", "error", err)
		case changed:
			r.logger.Info("certificate reloaded")
		}
	}
	return r.current.Load(), nil
}
