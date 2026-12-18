// SPDX-License-Identifier: Apache-2.0

package substitute_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ostendorf-cloud/static-server/internal/substitute"
	"github.com/ostendorf-cloud/static-server/internal/token"
)

// Every file is scanned for the marker, whatever its extension.
func TestAPlaceholderInAFileOfAnotherTypeStopsTheStart(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"page.htm", "data.csv", "notes.TXT.bak", "x", "a.php"} {
		fsys := fstest.MapFS{"index.html": {Data: []byte("<p>x</p>")}, name: {Data: []byte("a," + token.Value("origin") + "\n")}}
		if _, err := substitute.Apply(fsys, opts("", nil)); err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: Apply error = %v, want the file named", name, err)
		}
	}
	// A base path placeholder counts too, and so does a marker in the middle of a file.
	fsys := fstest.MapFS{"data.csv": {Data: []byte(strings.Repeat("a", 70000) + "/__ss_base__/x")}}
	if _, err := substitute.Apply(fsys, opts("", nil)); err == nil {
		t.Error("a placeholder after 70000 bytes was not found")
	}
}

func TestAMarkerOnTheBoundaryOfAChunkIsFound(t *testing.T) {
	t.Parallel()
	for offset := 65520; offset < 65560; offset++ {
		fsys := fstest.MapFS{"data.csv": {Data: []byte(strings.Repeat("a", offset) + token.Marker + "x__")}}
		if _, err := substitute.Apply(fsys, opts("", nil)); err == nil {
			t.Fatalf("a marker at offset %d was not found", offset)
		}
	}
}

func TestPrecompressedCopiesAreNotScannedAsText(t *testing.T) {
	t.Parallel()
	fsys := fstest.MapFS{"a.js": {Data: []byte("1")}, "a.js.gz": {Data: []byte("bytes " + token.Marker + "by chance")}}
	if _, err := substitute.Apply(fsys, opts("", nil)); err != nil {
		t.Errorf("Apply: %v", err)
	}
}

// A large file without a placeholder passes, and with one it stops the start.
func TestTheSizeLimitAppliesOnlyToFilesWithAPlaceholder(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	big := strings.Repeat("a", substitute.MaxFileBytes+1)
	if err := os.WriteFile(filepath.Join(dir, "big.js"), []byte(big), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := substitute.Apply(os.DirFS(dir), opts("", nil)); err != nil {
		t.Errorf("a large file without a placeholder: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "big.js"), []byte(big+token.Value("origin")), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := substitute.Apply(os.DirFS(dir), opts("", nil)); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("a large file with a placeholder: %v", err)
	}
}

// A placeholder in an unquoted attribute value or name stops the start, so a text value with a space
// cannot add an attribute.
func TestAPlaceholderOutsideQuotesStopsTheStart(t *testing.T) {
	t.Parallel()
	tok := token.Value("owner")
	for _, doc := range []string{
		"<img alt=" + tok + ">",
		"<img alt = " + tok + " src=x>",
		"<a href=" + token.Base + "/x>y</a>",
		"<div " + tok + ">x</div>",
		"<input value=" + tok + "/>",
	} {
		fsys := fstest.MapFS{"index.html": {Data: []byte(doc)}}
		_, err := substitute.Apply(fsys, opts("", map[string]string{"owner": "hi onerror=alert(1) x"}))
		if err == nil || !strings.Contains(err.Error(), "quoted") {
			t.Errorf("%q: Apply error = %v, want the quote rule", doc, err)
		}
	}
	for _, doc := range []string{`<img alt="` + tok + `">`, `<img alt='` + tok + `' src="y">`, `<p>` + tok + `</p>`} {
		fsys := fstest.MapFS{"index.html": {Data: []byte(doc)}}
		if _, err := substitute.Apply(fsys, opts("", map[string]string{"owner": "hi"})); err != nil {
			t.Errorf("%q: %v", doc, err)
		}
	}
}

// The extent of a removed element must be certain.
func TestRemovalNeedsACertainExtent(t *testing.T) {
	t.Parallel()
	o := opts("", map[string]string{"gone": "", "docs_url": "https://docs.example.com"})
	gone := token.Value("gone")
	failing := map[string]string{
		"list item without end tag":       "<ul><li data-x=\"" + gone + "\">A<li>B</ul><p>after</p>",
		"paragraph with a block inside":   "<p title=\"" + gone + "\">a<div>b</div></p><p>after</p>",
		"element that never ends":         "<div title=\"" + gone + "\">a<p>after</p>",
		"nested paragraph":                "<p title=\"" + gone + "\">a<p>b</p>",
		"table cell with a row inside":    "<table><tr><td title=\"" + gone + "\">a<tr><td>b</table>",
		"the last element without an end": "<section>x</section><span title=\"" + gone + "\">a",
	}
	for name, doc := range failing {
		if _, err := substitute.Content("index.html", []byte(doc), o); err == nil {
			t.Errorf("%s: Content accepted %q", name, doc)
		}
	}
	fine := map[string]string{
		"<ul><li data-x=\"" + gone + "\"><a>A</a></li><li>B</li></ul>": "<ul><li>B</li></ul>",
		"<p title=\"" + gone + "\">a <b>b</b></p><p>after</p>":         "<p>after</p>",
		"<div title=\"" + gone + "\"><div>a</div></div>z":              "z",
		"<img src=\"" + gone + "\"><p>after</p>":                       "<p>after</p>",
	}
	for doc, want := range fine {
		got, err := substitute.Content("index.html", []byte(doc), o)
		if err != nil || string(got) != want {
			t.Errorf("%q: got %q, %v; want %q", doc, got, err, want)
		}
	}
}

// A file cannot forge the escape of a literal marker with the private text of the server.
func TestAForgedEscapeStopsTheStart(t *testing.T) {
	t.Parallel()
	fsys := fstest.MapFS{"index.html": {Data: []byte("\x00ss\x00/" + token.Base)}}
	if _, err := substitute.Apply(fsys, opts("", nil)); err == nil || !strings.Contains(err.Error(), "keeps for itself") {
		t.Errorf("Apply error = %v", err)
	}
}
