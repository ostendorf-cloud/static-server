// SPDX-License-Identifier: Apache-2.0

//go:build smoke && (linux || darwin)

package smoke_test

import (
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// handOver starts the binary the way systemd does: the files follow the standard streams, and
// LISTEN_PID names the process. The variable must hold the number of the process that runs the
// server, which exists only after the start. A shell sets it and replaces itself with the server.
func handOver(t *testing.T, binary string, files []*os.File, env []string, args ...string) (*exec.Cmd, *buffer) {
	t.Helper()
	command := append([]string{"-c", `LISTEN_PID=$$ exec "$0" "$@"`, binary}, args...)
	cmd := exec.CommandContext(t.Context(), "sh", command...) //nolint:gosec // The binary this test built.
	// The run takes nothing from the environment of the machine.
	cmd.Env = append([]string{}, env...)
	cmd.ExtraFiles = files
	var out buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	return cmd, &out
}

func TestTheBinaryTakesItsSocketsFromSystemd(t *testing.T) {
	work := t.TempDir()
	binary := buildBinary(t, work)
	site := filepath.Join(work, "site")
	write(t, filepath.Join(site, "index.html"), "<!doctype html><title>home</title><p>home</p>")

	listen := func() (net.Listener, *os.File) {
		t.Helper()
		ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		file, err := ln.(*net.TCPListener).File()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_ = file.Close()
			_ = ln.Close()
		})
		return ln, file
	}

	t.Run("one socket is the site", func(t *testing.T) {
		ln, file := listen()
		// The address in the settings is one that nothing may open: the socket is used instead.
		cmd, out := handOver(t, binary, []*os.File{file}, []string{"LISTEN_FDS=1"},
			"serve", "--socket-activation", "--listen", "127.0.0.1:1", site)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		exited := make(chan struct{})
		go func() {
			defer close(exited)
			_ = cmd.Wait() // The test reads the output and the answers.
		}()
		t.Cleanup(func() {
			_ = cmd.Process.Kill() // An error says that the server is gone already.
			<-exited
		})
		// The test keeps its own copy of the socket open, so a connection waits until the server accepts.
		base := "http://" + ln.Addr().String()
		deadline := time.Now().Add(20 * time.Second)
		for request(t.Context(), http.MethodGet, base+"/healthz").code != http.StatusOK {
			select {
			case <-exited:
				t.Fatalf("the server exited:\n%s", out.String())
			case <-time.After(50 * time.Millisecond):
			}
			if time.Now().After(deadline) {
				t.Fatalf("the server did not answer on the socket:\n%s", out.String())
			}
		}
		if a := request(t.Context(), http.MethodGet, base+"/"); a.code != http.StatusOK || !strings.Contains(a.body, "<p>home</p>") {
			t.Errorf("GET / on the socket = %d %q", a.code, a.body)
		}
		if !strings.Contains(out.String(), ln.Addr().String()) {
			t.Errorf("the log does not name the address of the socket:\n%s", out.String())
		}
	})

	for name, tt := range map[string]struct {
		files []string
		env   []string
		args  []string
		want  string
	}{
		"no socket at all":                 {nil, nil, nil, "LISTEN_PID and LISTEN_FDS are not set"},
		"a number that is no socket":       {nil, []string{"LISTEN_FDS=1"}, nil, "is no socket"},
		"more sockets than the server has": {nil, []string{"LISTEN_FDS=4000000000"}, nil, "LISTEN_FDS must be a number"},
		"a socket for a listener that is off": {
			[]string{"site", "metrics"},
			[]string{"LISTEN_FDS=2", "LISTEN_FDNAMES=site:metrics"},
			nil, "that listener is off",
		},
		"two sockets without names": {[]string{"a", "b"}, []string{"LISTEN_FDS=2"}, nil, "LISTEN_FDNAMES"},
		"a file that is no socket":  {[]string{"file"}, []string{"LISTEN_FDS=1"}, nil, "is no socket"},
	} {
		t.Run(name, func(t *testing.T) {
			var files []*os.File
			for _, kind := range tt.files {
				if kind == "file" {
					file, err := os.Open(filepath.Join(site, "index.html")) //nolint:gosec // A file of this test.
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = file.Close() })
					files = append(files, file)
					continue
				}
				_, file := listen()
				files = append(files, file)
			}
			cmd, out := handOver(t, binary, files, tt.env, append([]string{"serve", "--socket-activation", site}, tt.args...)...)
			err := cmd.Run()
			if err == nil || !strings.Contains(out.String(), tt.want) {
				t.Errorf("the server = %v, want a failure with %q:\n%s", err, tt.want, out.String())
			}
		})
	}

	t.Run("sockets meant for another process", func(t *testing.T) {
		_, file := listen()
		cmd := exec.CommandContext(t.Context(), binary, "serve", "--socket-activation", site) //nolint:gosec // The binary this test built.
		cmd.Env = []string{"LISTEN_FDS=1", "LISTEN_PID=1"}
		cmd.ExtraFiles = []*os.File{file}
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), "does not name this process") {
			t.Errorf("the server = %v, want a failure:\n%s", err, out)
		}
	})
}
