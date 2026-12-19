// SPDX-License-Identifier: Apache-2.0

//go:build unix

package memfs_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/ostendorf-cloud/static-server/internal/memfs"
	"github.com/ostendorf-cloud/static-server/internal/rootfs"
)

// TestAPipeDoesNotHoldTheCopy puts a pipe without a writer into the directory. An ordinary open
// of it would wait for ever. The copy returns and leaves the pipe out, and the file system of
// the directory opens the pipe without waiting.
func TestAPipeDoesNotHoldTheCopy(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		t.Skipf("this system makes no pipe here: %v", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	type result struct {
		files *memfs.FS
		err   error
	}
	done := make(chan result, 1)
	go func() {
		files, err := memfs.Copy(rootfs.Of(root), 1<<20, nil)
		if err == nil {
			var f fs.File
			if f, err = rootfs.Of(root).Open("pipe"); err == nil {
				_ = f.Close()
			}
		}
		done <- result{files, err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("Copy and the open of the pipe: %v", r.err)
		}
		if _, err := fs.Stat(r.files, "pipe"); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the pipe is part of the copy: %v", err)
		}
		if data, err := fs.ReadFile(r.files, "index.html"); err != nil || string(data) != "x" {
			t.Errorf("index.html = %q, %v", data, err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the copy waits for the pipe")
	}
}
