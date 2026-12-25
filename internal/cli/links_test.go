// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"io"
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

// The serving rules leave a link out when its target is missing or outside the site, so it answers
// 404. Such a link named like a document must not stop check or serve.
func TestALinkedDocumentThatIsLeftOutStopsNothing(t *testing.T) {
	t.Parallel()
	outside := folder(t, map[string]string{"x.html": "<p>outside</p>"})
	dir := folder(t, map[string]string{
		"index.html":   "<p>home</p>",
		"page.html":    "<script>let a = 1</script>",
		".h/a.html":    "<p>hidden</p>",
		"sub/note.txt": "note",
	})
	for name, target := range map[string]string{
		"missing.html": "nowhere.html",
		"outside.html": filepath.Join(outside, "x.html"),
		"hidden.html":  ".h/a.html",
		"loop.html":    "loop.html",
		"folder.html":  "sub",
		"alias.html":   "page.html",
	} {
		if err := os.Symlink(filepath.FromSlash(target), filepath.Join(dir, name)); err != nil {
			t.Skipf("this system makes no links: %v", err)
		}
	}
	code, out, errOut := run(t.Context(), t, nil, "check", dir)
	if code != 0 || !strings.Contains(out, " 2 HTML documents") {
		t.Fatalf("check = %d %q %q, want 0 and 2 documents", code, out, errOut)
	}
	_, addrs := serveOnFree(t, 1, func(addrs []string) *running {
		return start(t, nil, "serve", "--listen", addrs[0], dir)
	})
	for _, name := range []string{"missing", "outside", "hidden", "loop", "folder"} {
		if code, body := status(t, "http://"+addrs[0]+"/"+name+".html"); code != http.StatusNotFound {
			t.Errorf("GET /%s.html = %d %q, want 404", name, code, body)
		}
	}
	// A link that is served has the content and the policy of its target.
	policies := map[string]string{}
	for _, name := range []string{"page", "alias"} {
		resp := waitFor(t, "http://"+addrs[0]+"/"+name+".html")
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || string(body) != "<script>let a = 1</script>" {
			t.Errorf("GET /%s.html = %d %q, want the page", name, resp.StatusCode, body)
		}
		policies[name] = resp.Header.Get("Content-Security-Policy")
	}
	if !strings.Contains(policies["page"], "'sha256-") || policies["alias"] != policies["page"] {
		t.Errorf("the policies are %q, want the one of the page with its hash for both", policies)
	}
}
