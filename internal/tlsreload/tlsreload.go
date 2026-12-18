// SPDX-License-Identifier: Apache-2.0

// Package tlsreload serves a TLS certificate from files and loads it again
// when the files change, without a restart. An orchestrator renews a
// certificate by replacing the files, so the server must pick them up.
package tlsreload

import (
	"crypto/tls"
	"fmt"
	"log/slog"
	"os"
	"sync"
	"time"
)

// CheckInterval is how often at most the server looks at the files.
const CheckInterval = 10 * time.Second

// Reloader holds the current certificate and loads a new one when the files change.
type Reloader struct {
	certFile, keyFile string
	now               func() time.Time
	logger            *slog.Logger

	mu      sync.Mutex
	current *tls.Certificate
	stamp   stamp
	checked time.Time
}

// stamp identifies the state of the two files. Reading through a link shows the
// state of its target, so a replaced link of an orchestrator counts as a change.
type stamp struct {
	certMod, keyMod   time.Time
	certSize, keySize int64
}

// New loads the certificate once. It fails when the files are missing or do not
// form a pair, so a wrong path stops the start. now is the clock.
func New(certFile, keyFile string, now func() time.Time, logger *slog.Logger) (*Reloader, error) {
	r := &Reloader{certFile: certFile, keyFile: keyFile, now: now, logger: logger}
	if err := r.load(); err != nil {
		return nil, err
	}
	r.checked = now()
	return r, nil
}

func (r *Reloader) stat() (stamp, error) {
	c, err := os.Stat(r.certFile)
	if err != nil {
		return stamp{}, fmt.Errorf("stat the certificate: %w", err)
	}
	k, err := os.Stat(r.keyFile)
	if err != nil {
		return stamp{}, fmt.Errorf("stat the key: %w", err)
	}
	return stamp{c.ModTime(), k.ModTime(), c.Size(), k.Size()}, nil
}

func (r *Reloader) load() error {
	st, err := r.stat()
	if err != nil {
		return err
	}
	cert, err := tls.LoadX509KeyPair(r.certFile, r.keyFile)
	if err != nil {
		return fmt.Errorf("load the certificate and the key: %w", err)
	}
	r.current, r.stamp = &cert, st
	return nil
}

// GetCertificate is the callback of tls.Config. Every CheckInterval it looks
// at the files. A broken new pair is logged and the old certificate stays, so a
// half written file never takes the server down.
func (r *Reloader) GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if now := r.now(); now.Sub(r.checked) >= CheckInterval {
		r.checked = now
		if st, err := r.stat(); err == nil && st != r.stamp {
			if err := r.load(); err != nil {
				r.logger.Error("reload the certificate", "error", err)
				r.stamp = st // Do not try again until the files change once more.
			} else {
				r.logger.Info("certificate reloaded")
			}
		} else if err != nil {
			r.logger.Error("check the certificate files", "error", err)
		}
	}
	return r.current, nil
}
