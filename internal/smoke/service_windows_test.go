// SPDX-License-Identifier: Apache-2.0

//go:build smoke && windows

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

	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// TestTheBinaryRunsAsAService installs the service, starts it through the service control
// manager, requests a page and removes it. It changes the system and needs the rights of an
// administrator, so it runs only in CI.
func TestTheBinaryRunsAsAService(t *testing.T) {
	if os.Getenv("CI") != "true" {
		t.Skip("the test installs a service into the system: the job smoke-windows runs it in CI")
	}
	// The account of the service reads a folder below ProgramData, and no folder of a user.
	work := filepath.Join(os.Getenv("ProgramData"), "static-server-smoke")
	if err := os.RemoveAll(work); err != nil { //nolint:gosec // A folder of this test on a machine that is thrown away.
		t.Fatal(err)
	}
	if err := os.MkdirAll(work, 0o755); err != nil { //nolint:gosec // The service account must read it.
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(work) }) //nolint:gosec // The same folder.
	binary := buildBinary(t, work)
	site := filepath.Join(work, "site")
	if err := os.MkdirAll(site, 0o755); err != nil { //nolint:gosec // The service account must read it.
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(site, "index.html"), []byte("<!doctype html><title>home</title><p>home</p>"), 0o644); err != nil { //nolint:gosec // The service account must read it.
		t.Fatal(err)
	}
	addr := freeAddr(t)

	run := func(args ...string) (string, error) {
		out, err := exec.CommandContext(t.Context(), binary, args...).CombinedOutput() //nolint:gosec // The binary this test built.
		return string(out), err
	}
	// A command line that cannot start is refused before anything is installed.
	if out, err := run("service", "install", "--listen", "nope", site); err == nil || !strings.Contains(out, "LISTEN_ADDR") {
		t.Fatalf("install with a bad address = %q, %v", out, err)
	}
	if out, err := run("service", "run", site); err == nil || !strings.Contains(out, "service control manager") {
		t.Errorf("service run from a console = %q, %v, want a refusal", out, err)
	}
	// The program of this test lies below ProgramData, where a normal user may write: refused.
	if out, err := run("service", "install", "--listen", addr, site); err == nil || !strings.Contains(out, "the program") || !strings.Contains(out, "does not lie below") {
		t.Fatalf("install of a program outside the folders of programs = %q, %v, want a refusal", out, err)
	}
	// A copy of the program below the folder of programs passes that check. Then the site
	// directory and a named manifest must lie there too.
	programs := filepath.Join(os.Getenv("ProgramFiles"), "static-server-smoke")
	if err := os.RemoveAll(programs); err != nil { //nolint:gosec // A folder of this test on a machine that is thrown away.
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(programs) }) //nolint:gosec // The same folder.
	trustedSite := filepath.Join(programs, "site")
	if err := os.MkdirAll(trustedSite, 0o755); err != nil { //nolint:gosec // The service account must read it.
		t.Fatal(err)
	}
	data, err := os.ReadFile(binary) //nolint:gosec // The binary this test built.
	if err != nil {
		t.Fatal(err)
	}
	trusted := filepath.Join(programs, "static-server.exe")
	manifestOutside := filepath.Join(work, "static-server.yaml")
	for path, content := range map[string][]byte{
		trusted: data, filepath.Join(trustedSite, "index.html"): []byte("<p>home</p>"), manifestOutside: []byte("mode: site\n"),
	} {
		if err := os.WriteFile(path, content, 0o755); err != nil { //nolint:gosec // The service account must read and run it.
			t.Fatal(err)
		}
	}
	runTrusted := func(args ...string) (string, error) {
		out, err := exec.CommandContext(t.Context(), trusted, args...).CombinedOutput() //nolint:gosec // A copy of the binary this test built.
		return string(out), err
	}
	if out, err := runTrusted("service", "install", "--listen", addr, site); err == nil || !strings.Contains(out, "the site directory") || !strings.Contains(out, "does not lie below") {
		t.Errorf("install with a site directory outside the folders of programs = %q, %v, want a refusal", out, err)
	}
	if out, err := runTrusted("service", "install", "--listen", addr, "--manifest", manifestOutside, trustedSite); err == nil || !strings.Contains(out, "the manifest") || !strings.Contains(out, "does not lie below") {
		t.Errorf("install with a manifest outside the folders of programs = %q, %v, want a refusal", out, err)
	}
	if out, err := run("service", "install", "--var", "x=y", "--allow-any-path", site); err == nil || !strings.Contains(out, "takes no --var") {
		t.Errorf("install with --var = %q, %v, want a refusal", out, err)
	}
	if out, err := run("service", "install", "--allow-any-path", "--listen", addr, site); err != nil {
		t.Fatalf("service install: %v\n%s", err, out)
	}
	t.Cleanup(func() { _, _ = run("service", "uninstall") })
	if out, err := run("service", "install", "--allow-any-path", "--listen", addr, site); err == nil {
		t.Errorf("a second install worked: %s", out)
	}

	manager, err := mgr.Connect()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = manager.Disconnect() }()
	service, err := manager.OpenService("static-server")
	if err != nil {
		t.Fatalf("the service is not there after the install: %v", err)
	}
	defer func() { _ = service.Close() }()
	config, err := service.Config()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.EqualFold(config.ServiceStartName, `NT AUTHORITY\LocalService`) || config.StartType != mgr.StartAutomatic {
		t.Errorf("the service runs as %q with the start type %d", config.ServiceStartName, config.StartType)
	}
	// The first port is taken on purpose, so every run proves the repeated start. An error says
	// that another process holds the port, which is the same case.
	if ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", addr); err == nil {
		defer func() { _ = ln.Close() }()
	}
	// The service has no output to read, so a port that was taken before the server bound it shows
	// only as a service that stopped. Then the service gets a new address and starts again.
	for attempt := 1; !startService(t, service, addr); attempt++ {
		if attempt == listenAttempts {
			t.Fatalf("the service stopped in each of %d attempts", listenAttempts)
		}
		next := freeAddr(t)
		config.BinaryPathName = strings.Replace(config.BinaryPathName, addr, next, 1)
		if err := service.UpdateConfig(config); err != nil {
			t.Fatalf("give the service a new address: %v", err)
		}
		t.Logf("the service stopped on %s, trying again on %s", addr, next)
		addr = next
	}
	base := "http://" + addr
	if a := request(t.Context(), http.MethodGet, base+"/"); a.code != http.StatusOK || !strings.Contains(a.body, "<p>home</p>") || a.header.Get("Content-Security-Policy") == "" {
		t.Errorf("GET / from the service = %d %q %v", a.code, a.body, a.header)
	}

	if out, err := run("service", "uninstall"); err != nil {
		t.Fatalf("service uninstall: %v\n%s", err, out)
	}
	if status, err := service.Query(); err == nil && status.State != svc.Stopped {
		t.Errorf("the service is in state %d after the removal", status.State)
	}
	if a := request(t.Context(), http.MethodGet, base+"/healthz"); a.code == http.StatusOK {
		t.Error("the server still answers after the removal")
	}
}

// startService starts the service and waits until the page of the site answers on addr. It
// returns false when the service stopped instead.
func startService(t *testing.T, service *mgr.Service, addr string) bool {
	t.Helper()
	if err := service.Start(); err != nil {
		t.Fatalf("start the service: %v", err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		status, err := service.Query()
		if err != nil {
			t.Fatalf("query the service: %v", err)
		}
		if status.State == svc.Stopped {
			t.Logf("the service stopped with exit code %d", status.ServiceSpecificExitCode)
			return false
		}
		if a := request(t.Context(), http.MethodGet, "http://"+addr+"/"); a.code == http.StatusOK && strings.Contains(a.body, "<p>home</p>") {
			return true
		}
		if time.Now().After(deadline) {
			t.Fatalf("the service did not answer: state %d, exit code %d", status.State, status.Win32ExitCode)
		}
		time.Sleep(200 * time.Millisecond)
	}
}
