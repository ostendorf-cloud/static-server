// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ostendorf-cloud/static-server/internal/cli"
)

// certificate writes a certificate and its key for 127.0.0.1 into dir and returns both paths.
func certificate(t *testing.T, dir string) (certFile, keyFile string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "example.com"},
		DNSNames:     []string{"example.com"},
		IPAddresses:  []net.IP{net.IPv4(127, 0, 0, 1)},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	certFile, keyFile = filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
	for path, block := range map[string]*pem.Block{
		certFile: {Type: "CERTIFICATE", Bytes: der},
		keyFile:  {Type: "EC PRIVATE KEY", Bytes: keyDER},
	} {
		if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return certFile, keyFile
}

// layout is a site directory next to a folder for the files of TLS.
type layout struct {
	parent, public, manifest string
}

func newLayout(t *testing.T) layout {
	t.Helper()
	parent := t.TempDir()
	l := layout{parent: parent, public: filepath.Join(parent, "public"), manifest: filepath.Join(parent, "static-server.yaml")}
	if err := os.MkdirAll(filepath.Join(l.public, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{filepath.Join(l.public, "index.html"): "<p>home</p>", l.manifest: ""} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return l
}

func (l layout) environ(certFile, keyFile string, extra ...string) []string {
	return append([]string{
		"STATIC_SERVER_DIR=" + l.public, "STATIC_SERVER_MANIFEST=" + l.manifest,
		"STATIC_SERVER_TLS_CERT_FILE=" + certFile, "STATIC_SERVER_TLS_KEY_FILE=" + keyFile,
	}, extra...)
}

func TestTheServerRefusesTLSFilesInsideTheSiteDirectory(t *testing.T) {
	t.Parallel()
	for name, place := range map[string]func(t *testing.T, l layout) (certFile, keyFile, want string){
		"the key in the directory": func(t *testing.T, l layout) (string, string, string) {
			certFile, _ := certificate(t, filepath.Join(l.parent, "tls"))
			_, keyFile := certificate(t, l.public)
			return certFile, keyFile, "TLS_KEY_FILE"
		},
		"the certificate in the directory": func(t *testing.T, l layout) (string, string, string) {
			_, keyFile := certificate(t, filepath.Join(l.parent, "tls"))
			certFile, _ := certificate(t, filepath.Join(l.public, "sub"))
			return certFile, keyFile, "TLS_CERT_FILE"
		},
		"both in a hidden folder of the directory": func(t *testing.T, l layout) (string, string, string) {
			certFile, keyFile := certificate(t, filepath.Join(l.public, ".tls"))
			return certFile, keyFile, "TLS_CERT_FILE"
		},
		"the key named through a link that leads into the directory": func(t *testing.T, l layout) (string, string, string) {
			certFile, _ := certificate(t, filepath.Join(l.parent, "tls"))
			_, target := certificate(t, filepath.Join(l.public, "sub"))
			link := filepath.Join(l.parent, "key-link")
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("this system makes no links: %v", err)
			}
			return certFile, link, "TLS_KEY_FILE"
		},
		"the certificate named through a linked folder": func(t *testing.T, l layout) (string, string, string) {
			_, keyFile := certificate(t, filepath.Join(l.parent, "tls"))
			certificate(t, filepath.Join(l.public, "sub"))
			link := filepath.Join(l.parent, "folder-link")
			if err := os.Symlink(filepath.Join(l.public, "sub"), link); err != nil {
				t.Skipf("this system makes no links: %v", err)
			}
			return filepath.Join(link, "tls.crt"), keyFile, "TLS_CERT_FILE"
		},
		"a path with dots that leads into the directory": func(t *testing.T, l layout) (string, string, string) {
			certFile, _ := certificate(t, filepath.Join(l.parent, "tls"))
			certificate(t, l.public)
			return certFile, filepath.Join(l.parent, "tls", "..", "public", "sub", "..", "tls.key"), "TLS_KEY_FILE"
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newLayout(t)
			certFile, keyFile, want := place(t, l)
			for _, command := range []string{"serve", "check"} {
				environ := l.environ(certFile, keyFile, "STATIC_SERVER_LISTEN_ADDR="+freeAddr(t))
				code, _, errOut := run(t.Context(), t, environ, command)
				if code != 1 || !strings.Contains(errOut, want) || !strings.Contains(errOut, "inside the site directory") {
					t.Errorf("%s = %d %q, want 1 and a refusal that names %s", command, code, errOut, want)
				}
			}
		})
	}
}

// TestTheSiteDirectoryNamedThroughALinkIsResolved names the directory by a link. The key lies in
// the real directory, so the server still refuses.
func TestTheSiteDirectoryNamedThroughALinkIsResolved(t *testing.T) {
	t.Parallel()
	l := newLayout(t)
	certFile, _ := certificate(t, filepath.Join(l.parent, "tls"))
	_, keyFile := certificate(t, l.public)
	link := filepath.Join(l.parent, "public-link")
	if err := os.Symlink(l.public, link); err != nil {
		t.Skipf("this system makes no links: %v", err)
	}
	environ := []string{
		"STATIC_SERVER_DIR=" + link, "STATIC_SERVER_MANIFEST=" + l.manifest,
		"STATIC_SERVER_TLS_CERT_FILE=" + certFile, "STATIC_SERVER_TLS_KEY_FILE=" + keyFile,
	}
	if code, _, errOut := run(t.Context(), t, environ, "check"); code != 1 || !strings.Contains(errOut, "inside the site directory") {
		t.Errorf("check = %d %q, want a refusal", code, errOut)
	}
}

// TestAFileWithTheContentOfTheKeyIsNeverServed keeps the key and the certificate outside of the
// directory, as the server demands, and puts their bytes into the directory under other names:
// as a copy, as a hard link, as a precompressed copy of another file and behind a link. The
// server starts and serves none of them.
func TestAFileWithTheContentOfTheKeyIsNeverServed(t *testing.T) {
	t.Parallel()
	l := newLayout(t)
	certFile, keyFile := certificate(t, filepath.Join(l.parent, "tls"))
	key, err := os.ReadFile(keyFile) //nolint:gosec // A file of this test.
	if err != nil {
		t.Fatal(err)
	}
	cert, err := os.ReadFile(certFile) //nolint:gosec // A file of this test.
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(l.public, filepath.FromSlash(name)), data, 0o600); err != nil { //nolint:gosec // A file of this test.
			t.Fatal(err)
		}
	}
	write("copy.txt", key)
	write("sub/backup.pem", key)
	write("cert-copy.txt", cert)
	write("app.js", []byte("plain()"))
	write("app.js.gz", key)
	write("app.js.br", key)
	write("other.txt", []byte("other"))
	// A file of the same size with other bytes is an ordinary file.
	write("same-size.txt", bytes.Repeat([]byte("x"), len(key)))
	paths := []string{"/copy.txt", "/sub/backup.pem", "/cert-copy.txt", "/app.js.gz", "/app.js.br"}
	if err := os.Link(keyFile, filepath.Join(l.public, "hard.txt")); err == nil {
		paths = append(paths, "/hard.txt")
	}
	if err := os.Symlink("copy.txt", filepath.Join(l.public, "link.txt")); err == nil {
		paths = append(paths, "/link.txt")
	}
	if err := os.Symlink(keyFile, filepath.Join(l.public, "out.txt")); err == nil {
		paths = append(paths, "/out.txt")
	}

	addr := freeAddr(t)
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan int, 1)
	var out, errOut bytes.Buffer
	go func() {
		done <- cli.Run(ctx, []string{"serve"}, cli.Process{
			Environ: l.environ(certFile, keyFile, "STATIC_SERVER_LISTEN_ADDR="+addr), Stdout: &out, Stderr: &errOut,
		})
	}()
	t.Cleanup(func() {
		stop()
		<-done
	})
	client := &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS13}, //nolint:gosec // The certificate of this test.
	}}
	get := func(path string, headers map[string]string) (int, string) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://"+addr+path, nil)
			if err != nil {
				t.Fatal(err)
			}
			for name, value := range headers {
				req.Header.Set(name, value)
			}
			resp, err := client.Do(req)
			if err == nil {
				body, _ := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				return resp.StatusCode, string(body)
			}
			select {
			case code := <-done:
				done <- code
				t.Fatalf("the server exited with %d: %s", code, errOut.String())
			case <-time.After(20 * time.Millisecond):
			}
			if time.Now().After(deadline) {
				t.Fatalf("the server did not answer %s: %v", path, err)
			}
		}
	}
	if code, body := get("/", nil); code != http.StatusOK || body != "<p>home</p>" {
		t.Fatalf("GET / = %d %q", code, body)
	}
	for _, path := range paths {
		if code, body := get(path, nil); code != http.StatusNotFound || strings.Contains(body, "PRIVATE KEY") || strings.Contains(body, "CERTIFICATE") {
			t.Errorf("GET %s = %d %.40q, want 404", path, code, body)
		}
	}
	for _, accept := range []string{"gzip", "br", "br, gzip", ""} {
		if code, body := get("/app.js", map[string]string{"Accept-Encoding": accept}); code != http.StatusOK || body != "plain()" {
			t.Errorf("GET /app.js with %q = %d %.40q, want the plain file", accept, code, body)
		}
	}
	for path, want := range map[string]string{"/other.txt": "other", "/same-size.txt": strings.Repeat("x", len(key))} {
		if code, body := get(path, nil); code != http.StatusOK || body != want {
			t.Errorf("GET %s = %d %.40q, want the file", path, code, body)
		}
	}
}
