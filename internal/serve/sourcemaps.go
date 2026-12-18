// SPDX-License-Identifier: Apache-2.0

package serve

import (
	"bytes"
	"io/fs"
	"path"
	"strings"
)

// SourceMaps lists the files of a site that ship source maps: a file that ends in .map, and a
// script or style sheet that names one in a sourceMappingURL comment. A source map shows the
// source of a build to everyone who asks, so an image may refuse to ship any.
func SourceMaps(fsys fs.FS) ([]string, error) {
	var found []string
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		ext := strings.ToLower(path.Ext(name))
		if ext == ".map" {
			found = append(found, name+": a source map file")
			return nil
		}
		if ext != ".js" && ext != ".mjs" && ext != ".css" {
			return nil
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}
		if bytes.Contains(data, []byte("sourceMappingURL=")) {
			found = append(found, name+": a sourceMappingURL comment")
		}
		return nil
	})
	return found, err
}
