// SPDX-License-Identifier: Apache-2.0

package serve_test

import (
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ostendorf-cloud/static-server/internal/manifest"
	"github.com/ostendorf-cloud/static-server/internal/memfs"
	"github.com/ostendorf-cloud/static-server/internal/serve"
	"github.com/ostendorf-cloud/static-server/internal/settings"
	"github.com/ostendorf-cloud/static-server/internal/token"
)

// TestAChangedFileIsHeldOnce builds the app over a copy in memory. The original of a file that
// the settings changed and its precompressed copy are given back, and every answer stays.
func TestAChangedFileIsHeldOnce(t *testing.T) {
	t.Parallel()
	changed := "home: " + token.Base + "/\n"
	const same = "the same for every setting\n"
	source := fstest.MapFS{
		"index.html":  {Data: []byte("<!doctype html><title>home</title>")},
		"changed.txt": {Data: []byte(changed)}, "changed.txt.gz": {Data: pack(t, "gzip", changed)},
		"same.txt": {Data: []byte(same)}, "same.txt.gz": {Data: pack(t, "gzip", same)},
		"alias.txt": {Data: []byte("changed.txt"), Mode: fs.ModeSymlink},
	}
	files, err := memfs.Copy(source, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	m, err := manifest.Parse(strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	s, err := settings.Load(m, nil, settings.Options{})
	if err != nil {
		t.Fatal(err)
	}
	app, err := serve.NewApp(files, s)
	if err != nil {
		t.Fatal(err)
	}
	h := serve.Handler(app, serve.OptionsOf(s), slog.New(slog.DiscardHandler), nil)

	for _, name := range []string{"changed.txt", "changed.txt.gz"} {
		if data, err := fs.ReadFile(files, name); err != nil || len(data) != 0 {
			t.Errorf("the copy still holds %d bytes of %s, %v", len(data), name, err)
		}
	}
	for _, target := range []string{"/changed.txt", "/alias.txt"} {
		if got := get(t, h, target); got.Code != http.StatusOK || got.body != "home: /\n" {
			t.Errorf("GET %s = %d %q", target, got.Code, got.body)
		}
	}
	if got := get(t, h, "/changed.txt.gz"); got.Code != http.StatusNotFound {
		t.Errorf("GET /changed.txt.gz = %d, want 404", got.Code)
	}
	for target, name := range map[string]string{"/same.txt": "same.txt", "/same.txt.gz": "same.txt.gz"} {
		if got := get(t, h, target); got.Code != http.StatusOK || got.body != string(source[name].Data) {
			t.Errorf("GET %s = %d with %d bytes, want the file byte for byte", target, got.Code, len(got.body))
		}
	}
}
