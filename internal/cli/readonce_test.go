// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// gzipped compresses a text the way a build writes a precompressed copy.
func gzipped(t *testing.T, plain string) string {
	t.Helper()
	var out bytes.Buffer
	w := gzip.NewWriter(&out)
	if _, err := w.Write([]byte(plain)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// page requests a path and returns the status, the body and the headers.
func page(t *testing.T, url string, headers map[string]string) (int, string, http.Header) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode, string(body), resp.Header
}

// TestAFileThatChangesUnderARunningServerIsNotServed starts the server without watch mode and
// then changes the directory in every way. The server keeps serving what it read at start, and
// the policy and the validators still belong to that content.
func TestAFileThatChangesUnderARunningServerIsNotServed(t *testing.T) {
	t.Parallel()
	const home = "<!doctype html><title>home</title><script>first()</script><p>home</p>"
	parent := t.TempDir()
	dir := filepath.Join(parent, "site")
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("index.html", home)
	write("docs/index.html", "<!doctype html><title>docs</title><p>docs</p>")
	write("assets/app.js", "first()")
	write("assets/app.js.gz", gzipped(t, "first()"))
	write("gone.txt", "still here")
	write(".env", "SECRET-DOT")
	if err := os.WriteFile(filepath.Join(parent, "outside.txt"), []byte("SECRET-OUTSIDE"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, addrs := serveOnFree(t, 1, func(addrs []string) *running {
		return start(t, nil, "serve", "--listen", addrs[0], dir)
	})
	addr := addrs[0]
	base := "http://" + addr
	first := waitFor(t, base+"/")
	_ = first.Body.Close()

	type answer struct {
		code   int
		body   string
		policy string
		etag   string
	}
	ask := func(path string, headers map[string]string) answer {
		code, body, header := page(t, base+path, headers)
		return answer{code, body, header.Get("Content-Security-Policy"), header.Get("ETag")}
	}
	paths := []string{"/", "/docs/", "/assets/app.js", "/gone.txt"}
	before := map[string]answer{}
	for _, path := range paths {
		before[path] = ask(path, nil)
		if before[path].code != http.StatusOK {
			t.Fatalf("GET %s before the change = %d", path, before[path].code)
		}
	}
	zipped := ask("/assets/app.js", map[string]string{"Accept-Encoding": "gzip"})
	if !strings.Contains(before["/"].policy, "'sha256-") {
		t.Fatalf("the policy of the page has no hash: %q", before["/"].policy)
	}

	// The directory changes: new content with another script and a placeholder, a removed file,
	// a new file, a new copy, a file replaced by a link to a hidden file and by one that leaves.
	write("index.html", "<!doctype html><title>home</title><script>second()</script><p>changed https://__ss_origin__.invalid</p>")
	write("docs/index.html", "<p>changed</p>")
	write("assets/app.js", "second()")
	write("assets/app.js.gz", "GZIP-SECOND")
	write("assets/app.js.br", "BROTLI-NEW")
	write("new.html", "<script>new()</script>")
	if err := os.Remove(filepath.Join(dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	links := os.Symlink(".env", filepath.Join(dir, "leak.txt")) == nil &&
		os.Symlink("../outside.txt", filepath.Join(dir, "out.txt")) == nil
	if err := os.Remove(filepath.Join(dir, "docs", "index.html")); err == nil && links {
		_ = os.Symlink("../../outside.txt", filepath.Join(dir, "docs", "index.html"))
	}

	for _, path := range paths {
		if after := ask(path, nil); after != before[path] {
			t.Errorf("GET %s after the change:\n got %+v\nwant %+v", path, after, before[path])
		}
	}
	if after := ask("/assets/app.js", map[string]string{"Accept-Encoding": "gzip"}); after != zipped || after.body != gzipped(t, "first()") {
		t.Errorf("the compressed copy after the change = %+v, want %+v", after, zipped)
	}
	if after := ask("/assets/app.js", map[string]string{"Accept-Encoding": "br"}); after.body != "first()" {
		t.Errorf("a copy that came after the start is served: %+v", after)
	}
	// The validator of the start still answers 304: it belongs to the content that is served.
	if after := ask("/", map[string]string{"If-None-Match": before["/"].etag}); after.code != http.StatusNotModified {
		t.Errorf("GET / with the ETag of the start = %d, want 304", after.code)
	}
	for _, path := range []string{"/new.html", "/leak.txt", "/out.txt", "/.env", "/assets/app.js.br"} {
		if after := ask(path, nil); after.code != http.StatusNotFound || strings.Contains(after.body, "SECRET") {
			t.Errorf("GET %s after the change = %d %q, want 404", path, after.code, after.body)
		}
	}
}
