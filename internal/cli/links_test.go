// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A mounted volume of Kubernetes links a file through a linked folder.
func TestALinkThroughALinkedFolderIsServed(t *testing.T) {
	t.Parallel()
	const data = "..2026_01_02_03_04_05.123"
	dir := folder(t, map[string]string{data + "/index.html": "<p>mounted</p>"})
	for _, link := range [][2]string{{"..data", data}, {"index.html", "..data/index.html"}} {
		if err := os.Symlink(filepath.FromSlash(link[1]), filepath.Join(dir, link[0])); err != nil {
			t.Skipf("this system makes no links: %v", err)
		}
	}
	if code, out, errOut := run(t.Context(), t, nil, "check", dir); code != 0 || !strings.HasPrefix(out, "ok:") {
		t.Fatalf("check = %d %q %q, want 0", code, out, errOut)
	}
	_, addrs := serveOnFree(t, 1, func(addrs []string) *running {
		return start(t, nil, "serve", "--listen", addrs[0], dir)
	})
	if code, body := status(t, "http://"+addrs[0]+"/"); code != http.StatusOK || body != "<p>mounted</p>" {
		t.Errorf("GET / = %d %q, want the page", code, body)
	}
}
