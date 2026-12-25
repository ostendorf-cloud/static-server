// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// eventually asks for a page until it has the wanted body.
func eventually(t *testing.T, url, want string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		code, body := status(t, url)
		if code == http.StatusOK && body == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("GET %s = %d %q, want %q", url, code, body, want)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestWatchReadsTheSiteAgainAndKeepsTheLastGoodState(t *testing.T) {
	t.Parallel()
	dir := folder(t, map[string]string{"index.html": "<p>one</p>"})
	index := filepath.Join(dir, "index.html")
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r, addrs := serveOnFree(t, 1, func(addrs []string) *running {
		return start(t, nil, "serve", "--watch", "--listen", addrs[0], dir)
	})
	addr := addrs[0]
	base := "http://" + addr
	eventually(t, base+"/", "<p>one</p>")

	write(index, "<p>two, a longer page</p>")
	eventually(t, base+"/", "<p>two, a longer page</p>")

	// A new file and a manifest that appears are part of the next state. A hidden file and links
	// that appear follow the rules of every start: nothing hidden and nothing outside is served.
	write(filepath.Join(filepath.Dir(dir), "outside.txt"), "SECRET-OUTSIDE")
	write(filepath.Join(dir, ".env"), "SECRET-DOT")
	links := os.Symlink(".env", filepath.Join(dir, "leak.txt")) == nil &&
		os.Symlink("../outside.txt", filepath.Join(dir, "out.txt")) == nil &&
		os.Symlink("new.txt", filepath.Join(dir, "alias.txt")) == nil
	write(filepath.Join(dir, "new.txt"), "new")
	eventually(t, base+"/new.txt", "new")
	if links {
		eventually(t, base+"/alias.txt", "new")
	}
	for _, path := range []string{"/.env", "/leak.txt", "/out.txt", "/../outside.txt"} {
		if code, body := status(t, base+path); code != http.StatusNotFound || strings.Contains(body, "SECRET") {
			t.Errorf("GET %s = %d %q, want 404", path, code, body)
		}
	}
	write(filepath.Join(dir, "static-server.yaml"), "mode: spa\n")
	eventually(t, base+"/new.txt", "new")
	eventually(t, base+"/some/route", "<p>two, a longer page</p>")
	if code, _ := status(t, base+"/static-server.yaml"); code == http.StatusOK {
		t.Error("the manifest that appeared is served")
	}

	// States that fail the check: the server keeps what it serves.
	// Each broken state is logged once, and the server keeps the last good page.
	failures := 0
	for name, breakIt := range map[string]func(){
		"a manifest that is wrong":   func() { write(filepath.Join(dir, "static-server.yaml"), "mode: nope\n") },
		"a placeholder that is left": func() { write(index, "<a href=\"https://__ss_undeclared__.invalid\">x</a> and more text") },
		"no index":                   func() { _ = os.Remove(index) },
	} {
		breakIt()
		failures++
		deadline := time.Now().Add(20 * time.Second)
		for strings.Count(r.stdout.String(), "keeps the last good state") < failures {
			if time.Now().After(deadline) {
				t.Fatalf("%s: the log has no line about the failed reload:\n%s", name, r.stdout.String())
			}
			time.Sleep(50 * time.Millisecond)
		}
		if code, body := status(t, base+"/"); code != http.StatusOK || body != "<p>two, a longer page</p>" {
			t.Fatalf("%s: GET / = %d %q, want the last good page", name, code, body)
		}
	}

	write(filepath.Join(dir, "static-server.yaml"), "mode: site\n")
	write(index, "<p>three, fixed again</p>")
	eventually(t, base+"/", "<p>three, fixed again</p>")
	if code, body := status(t, base+"/some/route"); code != http.StatusNotFound {
		t.Errorf("GET /some/route after the manifest went back to site = %d %q, want 404\n%s", code, body, r.stdout.String())
	}
}

// retry repeats a change of the directory for a few seconds: on Windows a look can hold it.
func retry(t *testing.T, change func() error) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := change()
		if err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// A build tool may delete the output folder and create it again.
func TestWatchFollowsADirectoryThatIsReplaced(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "public")
	index := filepath.Join(dir, "index.html")
	write := func(content string) {
		t.Helper()
		retry(t, func() error { return os.WriteFile(index, []byte(content), 0o600) })
	}
	create := func(content string) {
		t.Helper()
		retry(t, func() error { return os.MkdirAll(dir, 0o750) })
		write(content)
	}
	remove := func() {
		t.Helper()
		retry(t, func() error { return os.RemoveAll(dir) })
	}
	create("<p>zero</p>")
	r, addrs := serveOnFree(t, 1, func(addrs []string) *running {
		return start(t, nil, "serve", "--watch", "--listen", addrs[0], dir)
	})
	base := "http://" + addrs[0]
	// A change that is served shows that the watch is looking.
	eventually(t, base+"/", "<p>zero</p>")
	write("<p>one</p>")
	eventually(t, base+"/", "<p>one</p>")

	remove()
	create("<p>two</p>")
	eventually(t, base+"/", "<p>two</p>")
	write("<p>two, changed</p>")
	eventually(t, base+"/", "<p>two, changed</p>")

	const failed = "open the site directory"
	before := strings.Count(r.stdout.String(), failed)
	remove()
	deadline := time.Now().Add(20 * time.Second)
	for strings.Count(r.stdout.String(), failed) == before {
		if time.Now().After(deadline) {
			t.Fatalf("the log has no line about the missing directory:\n%s", r.stdout.String())
		}
		time.Sleep(50 * time.Millisecond)
	}
	if code, body := status(t, base+"/"); code != http.StatusOK || body != "<p>two, changed</p>" {
		t.Fatalf("GET / without the directory = %d %q, want the last page", code, body)
	}

	create("<p>three</p>")
	eventually(t, base+"/", "<p>three</p>")
}

func TestWatchIsRefusedOffTheLoopback(t *testing.T) {
	t.Parallel()
	dir := folder(t, map[string]string{"index.html": "<p>one</p>"})
	for name, tt := range map[string]struct {
		environ []string
		args    []string
		want    string
	}{
		"every interface":          {nil, []string{"--watch", "--listen", ":3000", dir}, "loopback"},
		"the unspecified address":  {nil, []string{"--watch", "--listen", "0.0.0.0:3000", dir}, "loopback"},
		"an address of a network":  {nil, []string{"--watch", "--listen", "192.0.2.1:3000", dir}, "loopback"},
		"a name":                   {nil, []string{"--watch", "--listen", "localhost:3000", dir}, "loopback"},
		"IPv6 on every interface":  {nil, []string{"--watch", "--listen", "[::]:3000", dir}, "loopback"},
		"the default of the image": {[]string{"STATIC_SERVER_DIR=" + dir}, []string{"--watch"}, "loopback"},
		"the variable":             {[]string{"STATIC_SERVER_WATCH=true", "STATIC_SERVER_LISTEN_ADDR=:3000"}, []string{dir}, "loopback"},
		"socket activation":        {nil, []string{"--watch", "--socket-activation", dir}, "SOCKET_ACTIVATION"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			code, _, errOut := run(t.Context(), t, tt.environ, append([]string{"serve"}, tt.args...)...)
			if code != 1 || !strings.Contains(errOut, "STATIC_SERVER_WATCH") || !strings.Contains(errOut, tt.want) {
				t.Errorf("serve %v = %d %q, want 1 with %q", tt.args, code, errOut, tt.want)
			}
		})
	}
}

// The watcher of a start that fails still runs while the error is logged, so it must not share the
// settings with it. Without that, the race detector fails this test. The race depends on timing,
// so the start is repeated.
func TestWatchOnATakenPortReportsTheAddress(t *testing.T) {
	t.Parallel()
	taken, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = taken.Close() })
	addr := taken.Addr().String()
	dir := folder(t, map[string]string{"index.html": "<p>one</p>"})
	for range 10 {
		r := start(t, nil, "serve", "--watch", "--listen", addr, dir)
		select {
		case <-r.done:
		case <-time.After(15 * time.Second):
			t.Fatal("the start on a taken port did not end")
		}
		if r.code != 1 || !strings.Contains(r.stderr.String(), "listen on "+addr) {
			t.Errorf("serve --watch on a taken port = %d %q, want 1 with the address", r.code, r.stderr.String())
		}
	}
}
