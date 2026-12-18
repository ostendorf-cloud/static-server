// SPDX-License-Identifier: Apache-2.0

package manifest_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/static-server/internal/manifest"
)

// TestEveryManifestInTheDocsParses runs the examples of the documentation through the parser: a
// code block that starts with `mode:` is a manifest, and it must be a valid one.
func TestEveryManifestInTheDocsParses(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..", "docs")
	block := regexp.MustCompile("(?s)```yaml\n(mode:.*?)```")
	var checked int
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".md") {
			return err
		}
		data, err := os.ReadFile(path) //nolint:gosec // A path of the repository.
		if err != nil {
			return err
		}
		for _, match := range block.FindAllStringSubmatch(string(data), -1) {
			checked++
			if _, err := manifest.Parse(strings.NewReader(match[1])); err != nil {
				t.Errorf("%s: %v\n%s", path, err, match[1])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 6 {
		t.Errorf("only %d manifests found in the docs: the pattern is wrong", checked)
	}
}
