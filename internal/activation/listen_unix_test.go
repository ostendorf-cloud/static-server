// SPDX-License-Identifier: Apache-2.0

//go:build linux || darwin

package activation_test

import (
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/ostendorf-cloud/static-server/internal/activation"
)

// handOver returns a new file number for what f holds, as systemd would hand it over. Listeners
// takes the number over and closes it, and f stays with the test.
func handOver(t *testing.T, f interface{ File() (*os.File, error) }) int {
	t.Helper()
	file, err := f.File()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	return duplicate(t, file)
}

func duplicate(t *testing.T, file *os.File) int {
	t.Helper()
	fd, err := syscall.Dup(int(file.Fd())) //nolint:gosec // A file number.
	if err != nil {
		t.Fatal(err)
	}
	return fd
}

func listen(t *testing.T, network, address string) net.Listener {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), network, address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

func TestListenersServeOnTheSocket(t *testing.T) {
	t.Parallel()
	original := listen(t, "tcp", "127.0.0.1:0")
	fd := handOver(t, original.(*net.TCPListener))

	listeners, err := activation.Listeners([]activation.Socket{{FD: fd, Name: activation.Site}})
	if err != nil {
		t.Fatalf("Listeners: %v", err)
	}
	ln := listeners[activation.Site]
	if ln == nil || ln.Addr().String() != original.Addr().String() {
		t.Fatalf("the listener = %v, want the address %s", ln, original.Addr())
	}
	server := &http.Server{
		Handler:           http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "served") }),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() { _ = server.Serve(ln) }()
	t.Cleanup(func() { _ = server.Close() })

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+original.Addr().String()+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if string(body) != "served" {
		t.Errorf("the answer on the socket = %q", body)
	}
}

func TestListenersRefuseWhatIsNoListeningTCPSocket(t *testing.T) {
	t.Parallel()
	plain, err := os.Create(filepath.Join(t.TempDir(), "file")) //nolint:gosec // A file of this test.
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = plain.Close() })

	// A short path: the name of a socket has a small limit.
	short, err := os.MkdirTemp("", "ss")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(short) })
	unix := listen(t, "unix", filepath.Join(short, "s"))

	tcp := listen(t, "tcp", "127.0.0.1:0")
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", tcp.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	type refusal struct {
		fd   int
		want string
	}
	cases := map[string]refusal{
		"a regular file":            {duplicate(t, plain), "is no socket"},
		"a unix socket":             {handOver(t, unix.(*net.UnixListener)), "no TCP socket"},
		"a number far out of range": {1 << 30, "is no socket"},
	}
	// Only Linux, the system of systemd, says whether a socket listens.
	if runtime.GOOS == "linux" {
		cases["a connection"] = refusal{handOver(t, conn.(*net.TCPConn)), "no listening socket"}
	}
	for name, tt := range cases {
		got, err := activation.Listeners([]activation.Socket{{FD: tt.fd, Name: activation.Site}})
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: Listeners = %v, %v, want an error with %q", name, got, err, tt.want)
		}
		for _, ln := range got {
			_ = ln.Close()
		}
	}
}

// TestListenersCloseWhatTheyOpenedOnAnError hands over a good socket and a bad one. The good one
// must not stay open, or the port would listen without a server behind it. The test does not run
// in parallel, because it closes a file number that another test could have taken by then.
func TestListenersCloseWhatTheyOpenedOnAnError(t *testing.T) {
	original := listen(t, "tcp", "127.0.0.1:0")
	good := handOver(t, original.(*net.TCPListener))
	_, err := activation.Listeners([]activation.Socket{
		{FD: good, Name: activation.Site}, {FD: 1 << 30, Name: activation.Redirect},
	})
	if err == nil {
		t.Fatal("Listeners took a number that is no file")
	}
	// The number is free again: closing it once more fails.
	if err := syscall.Close(good); err == nil {
		t.Error("the good socket stayed open after the error")
	}
}
