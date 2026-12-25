// SPDX-License-Identifier: Apache-2.0

//go:build smoke

package smoke_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// requireAbsent returns an error unless every path is confirmed to be absent. A link that points
// nowhere is there, and a path that cannot be looked up counts as there too.
func requireAbsent(paths ...string) error {
	for _, path := range paths {
		if _, err := os.Lstat(path); err == nil {
			return fmt.Errorf("%s already exists", path)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("look for %s: %w", path, err)
		}
	}
	return nil
}

// TestAnythingThatExistsStopsTheInstallation covers the check that TestTheSampleUnitsServe makes
// before its first change. It needs neither sudo nor systemd.
func TestAnythingThatExistsStopsTheInstallation(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "static-server.service")
	write(t, file, "[Service]")
	absent := filepath.Join(dir, "absent")
	if err := requireAbsent(absent, filepath.Join(absent, "below")); err != nil {
		t.Errorf("absent paths are refused: %v", err)
	}
	tests := map[string]string{
		"a file":                          file,
		"a directory":                     dir,
		"a path that cannot be looked up": filepath.Join(dir, "a\x00b"),
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(absent, link); err == nil { // Windows may refuse to make a link.
		tests["a link that points nowhere"] = link
	}
	for name, path := range tests {
		t.Run(name, func(t *testing.T) {
			if err := requireAbsent(absent, path); err == nil || !strings.Contains(err.Error(), path) {
				t.Errorf("requireAbsent(%q) = %v, want an error that names the path", path, err)
			}
		})
	}
}
