// SPDX-License-Identifier: Apache-2.0

//go:build smoke && linux

package smoke_test

import (
	"bytes"
	"compress/gzip"
	"encoding/hex"
	"fmt"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/static-server/internal/token"
)

// memoryOf reads one value of /proc/<pid>/status in bytes.
func memoryOf(t *testing.T, pid int, key string) int {
	t.Helper()
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
	if err != nil {
		t.Fatal(err)
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if rest, ok := strings.CutPrefix(line, key+":"); ok {
			kib, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(rest), " kB"))
			if err != nil {
				t.Fatal(err)
			}
			return kib << 10
		}
	}
	t.Fatalf("/proc/%d/status has no %s", pid, key)
	return 0
}

// TestTheMemoryOfASiteOfKnownSize starts the server on a site where half of the files hold a
// placeholder and a compressed copy. The peak stays below twice the size, which the
// documentation builds its rule on, and after the start the server holds every file once.
func TestTheMemoryOfASiteOfKnownSize(t *testing.T) {
	const mib = 1 << 20
	dir := t.TempDir()
	site := filepath.Join(dir, "site")
	random := rand.NewChaCha8([32]byte{1})
	size := 0
	add := func(name string, data []byte) {
		size += len(data)
		write(t, filepath.Join(site, name), string(data))
	}
	add("index.html", []byte("<!doctype html><title>home</title>"))
	for i := range 16 {
		plain := make([]byte, mib)
		_, _ = random.Read(plain)
		add(fmt.Sprintf("image%d.png", i), plain)

		half := make([]byte, mib/2)
		_, _ = random.Read(half)
		text := append([]byte(token.Base+"/\n"), hex.EncodeToString(half)...)
		add(fmt.Sprintf("text%d.txt", i), text)
		var packed bytes.Buffer
		w := gzip.NewWriter(&packed)
		_, _ = w.Write(text)
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		add(fmt.Sprintf("text%d.txt.gz", i), packed.Bytes())
	}
	p, addr := serveOnFree(t, buildBinary(t, dir), site)
	if got := request(t.Context(), http.MethodGet, "http://"+addr+"/text0.txt"); got.code != http.StatusOK || !strings.HasPrefix(got.body, "/\n") {
		t.Fatalf("GET /text0.txt = %d", got.code)
	}
	peak, held := memoryOf(t, p.cmd.Process.Pid, "VmHWM"), memoryOf(t, p.cmd.Process.Pid, "RssAnon")
	t.Logf("site %d MiB, peak %d MiB, held %d MiB", size/mib, peak/mib, held/mib)
	if limit := 2*size + 8*mib; peak > limit {
		t.Errorf("the start needed %d MiB for a site of %d MiB, want at most %d", peak/mib, size/mib, limit/mib)
	}
	if limit := size + 16*mib; held > limit {
		t.Errorf("after the start the server holds %d MiB for a site of %d MiB, want at most %d", held/mib, size/mib, limit/mib)
	}
}
