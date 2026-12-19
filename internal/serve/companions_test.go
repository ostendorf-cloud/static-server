// SPDX-License-Identifier: Apache-2.0

package serve_test

import (
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ostendorf-cloud/static-server/internal/manifest"
	"github.com/ostendorf-cloud/static-server/internal/serve"
	"github.com/ostendorf-cloud/static-server/internal/settings"
	"github.com/ostendorf-cloud/static-server/internal/token"
)

// newApp builds the app for files and returns the error of the start.
func newApp(t *testing.T, files fstest.MapFS, env map[string]string) error {
	t.Helper()
	m, err := manifest.Parse(strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	s, err := settings.Load(m, env, settings.Options{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = serve.NewApp(files, s)
	return err
}

// TestACopyThatIsNotItsFileStopsTheStart gives a file precompressed copies that hold other
// bytes than the file. The server checks the plain file, so it must not serve such a copy.
func TestACopyThatIsNotItsFileStopsTheStart(t *testing.T) {
	t.Parallel()
	const page = "<!doctype html><title>home</title><script>checked()</script><p>home</p>"
	const other = "<!doctype html><title>home</title><script>other()</script><p>home</p>"
	for name, tt := range map[string]struct {
		file string
		data []byte
	}{
		"a brotli copy of another page":        {"index.html.br", pack(t, "br", other)},
		"a zstd copy of another page":          {"index.html.zst", pack(t, "zstd", other)},
		"a gzip copy of another page":          {"index.html.gz", pack(t, "gzip", other)},
		"a copy with a placeholder":            {"index.html.gz", pack(t, "gzip", page+token.Value("origin"))},
		"a copy that is longer":                {"index.html.br", pack(t, "br", page+" ")},
		"a copy that is shorter":               {"index.html.zst", pack(t, "zstd", page[:len(page)-1])},
		"a copy that is empty":                 {"index.html.gz", pack(t, "gzip", "")},
		"a copy that is no compressed data":    {"index.html.gz", []byte("GZIP")},
		"a brotli copy that is no brotli":      {"index.html.br", []byte(page)},
		"a zstd copy that is no zstd":          {"index.html.zst", []byte{0x28, 0xb5, 0x2f, 0xfd, 0xff, 0xff}},
		"a copy in the coding of another":      {"index.html.br", pack(t, "gzip", page)},
		"a copy that is cut off":               {"index.html.gz", pack(t, "gzip", page)[:20]},
		"a copy that decodes to a huge text":   {"index.html.gz", pack(t, "gzip", strings.Repeat("a", 64<<20))},
		"a zstd copy that decodes to a huge":   {"index.html.zst", pack(t, "zstd", strings.Repeat("a", 64<<20))},
		"a brotli copy that decodes to a huge": {"index.html.br", pack(t, "br", strings.Repeat("a", 64<<20))},
		"a copy of a script":                   {"app.js.gz", pack(t, "gzip", "other()")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			files := fstest.MapFS{
				"index.html": {Data: []byte(page)}, "app.js": {Data: []byte("checked()")},
				tt.file: {Data: tt.data},
			}
			err := newApp(t, files, nil)
			if err == nil || !strings.Contains(err.Error(), "the precompressed copy "+tt.file) {
				t.Errorf("NewApp = %v, want a refusal that names %s", err, tt.file)
			}
		})
	}
}

func TestCopiesThatAreTheirFilesStart(t *testing.T) {
	t.Parallel()
	const page = "<!doctype html><title>home</title><p>home</p>"
	files := fstest.MapFS{
		"index.html": {Data: []byte(page)}, "index.html.br": {Data: pack(t, "br", page)},
		"index.html.zst": {Data: pack(t, "zstd", page)}, "index.html.gz": {Data: pack(t, "gzip", page)},
		"empty.txt": {Data: nil}, "empty.txt.gz": {Data: pack(t, "gzip", "")},
		// A copy of a type that the server does not compress, and a copy without its file, are
		// ordinary files: nobody is served them in place of another file.
		"photo.png": {Data: []byte("png")}, "photo.png.gz": {Data: []byte("not a copy")},
		"orphan.js.br": {Data: []byte("not a copy")},
		// The copy of a file that the settings change is never served, so it is not judged.
		"changed.js":    {Data: []byte("var u='" + token.Value("origin") + "';")},
		"changed.js.gz": {Data: []byte("stale")},
	}
	if err := newApp(t, files, map[string]string{"STATIC_SERVER_PUBLIC_URL": "https://example.com"}); err != nil {
		t.Errorf("NewApp: %v", err)
	}
}
