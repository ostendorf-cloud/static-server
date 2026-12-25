// SPDX-License-Identifier: Apache-2.0

//go:build systemd && linux

package smoke_test

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// sudo runs a command as root and returns its output.
func sudo(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "sudo", append([]string{"-n"}, args...)...) //nolint:gosec // Fixed commands of this test.
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// TestTheSampleUnitsServe installs the units of the guide on this machine as they are, lets
// systemd open the port and requests a page. It changes the system, so it runs only in CI.
func TestTheSampleUnitsServe(t *testing.T) {
	if os.Getenv("CI") != "true" {
		t.Skip("the test installs units and a binary into the system: the job systemd runs it in CI")
	}
	const (
		program = "/usr/local/bin/static-server"
		site    = "/srv/www"
		page    = site + "/index.html"
		socket  = "/run/systemd/system/static-server.socket"
		service = "/run/systemd/system/static-server.service"
	)
	// A machine that already has one of these may serve a real site. Nothing is changed there.
	if err := requireAbsent(
		program, site, socket, service,
		"/etc/systemd/system/static-server.socket", "/etc/systemd/system/static-server.service",
		"/usr/lib/systemd/system/static-server.socket", "/usr/lib/systemd/system/static-server.service",
	); err != nil {
		t.Fatalf("the test changes nothing on this machine: %v", err)
	}
	must := func(args ...string) string {
		t.Helper()
		out, err := sudo(t.Context(), args...)
		if err != nil {
			t.Fatalf("%s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return out
	}
	work := t.TempDir()
	binary := buildBinary(t, work)
	index := filepath.Join(work, "index.html")
	write(t, index, "<!doctype html><title>home</title><p>home</p>")
	units := filepath.Join("..", "..", "build", "systemd")

	// undo registers the removal of one thing the test creates. The last one registered runs first.
	// The context of the test is already canceled when a cleanup runs, so it needs one of its own.
	undo := func(args ...string) {
		t.Cleanup(func() {
			if out, err := sudo(context.WithoutCancel(t.Context()), args...); err != nil {
				t.Errorf("clean up with %s: %v\n%s", strings.Join(args, " "), err, out)
			}
		})
	}
	undo("rm", "-f", program)
	must("install", "-m", "0755", binary, program)
	must("mkdir", "-m", "0755", site) // Fails when the directory exists, so only a new one is removed.
	undo("rmdir", site)
	undo("rm", "-f", page)
	must("install", "-m", "0644", index, page)
	undo("systemctl", "daemon-reload")
	undo("rm", "-f", socket, service)
	must("install", "-m", "0644", filepath.Join(units, "static-server.socket"), socket)
	must("install", "-m", "0644", filepath.Join(units, "static-server.service"), service)
	must("systemctl", "daemon-reload")
	undo("systemctl", "stop", "static-server.socket", "static-server.service")
	// The command also reads the other units of the machine. Only a line about these units counts.
	for line := range strings.SplitSeq(must("systemd-analyze", "verify", service), "\n") {
		if strings.Contains(line, "static-server") {
			t.Errorf("systemd-analyze verify has a finding: %s", line)
		}
	}
	must("systemctl", "start", "static-server.socket")

	var got answer
	deadline := time.Now().Add(30 * time.Second)
	for {
		if got = request(t.Context(), http.MethodGet, "http://127.0.0.1:8080/"); got.code == http.StatusOK {
			break
		}
		if time.Now().After(deadline) {
			log, _ := sudo(t.Context(), "journalctl", "--unit", "static-server.service", "--no-pager", "--lines", "50")
			t.Fatalf("the service did not answer: %d %q\n%s", got.code, got.body, log)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if !strings.Contains(got.body, "<p>home</p>") || got.header.Get("Content-Security-Policy") == "" {
		t.Errorf("GET / = %q with the headers %v", got.body, got.header)
	}
	if out := must("systemctl", "is-active", "static-server.service"); strings.TrimSpace(out) != "active" {
		t.Errorf("the service is %q", out)
	}
	shown := must("systemctl", "show", "static-server.service", "--property", "DynamicUser,PrivateNetwork,NoNewPrivileges")
	for _, want := range []string{"DynamicUser=yes", "PrivateNetwork=yes", "NoNewPrivileges=yes"} {
		if !strings.Contains(shown, want) {
			t.Errorf("the service runs without %s:\n%s", want, shown)
		}
	}
	t.Log(must("systemd-analyze", "security", "--no-pager", "static-server.service"))
}
