// SPDX-License-Identifier: Apache-2.0

//go:build unix

package watch_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/ostendorf-cloud/static-server/internal/rootfs"
	"github.com/ostendorf-cloud/static-server/internal/watch"
)

// swapped lists an entry as a small regular file and opens the pipe that took its place, as
// happens when a file is replaced between the listing and the read.
type swapped struct {
	fstest.MapFS
	pipe string
	root *os.Root
}

func (s swapped) Open(name string) (fs.File, error) {
	if name == "swapped.txt" {
		return rootfs.Of(s.root).Open(s.pipe)
	}
	return s.MapFS.Open(name)
}

// TestALookDoesNotWaitForAPipe puts a pipe without a writer where the listing saw a small file.
// An ordinary open of it would wait for ever and stop the watching for good.
func TestALookDoesNotWaitForAPipe(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		t.Skipf("this system makes no pipe here: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })

	type result struct {
		sums []string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		var r result
		// The directory itself, with the pipe listed as a pipe, and a listing that still shows
		// a regular file where the pipe is by now.
		for _, fsys := range []fs.FS{
			rootfs.Of(root),
			swapped{MapFS: fstest.MapFS{"swapped.txt": {Data: []byte("small")}, "index.html": {Data: []byte("x")}}, pipe: "pipe", root: root},
		} {
			sum, err := watch.Snapshot(fsys)
			if err != nil {
				r.err = err
				break
			}
			r.sums = append(r.sums, sum)
		}
		done <- r
	}()
	select {
	case r := <-done:
		if r.err != nil || len(r.sums) != 2 {
			t.Fatalf("Snapshot: %v", r.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the look waits for the pipe")
	}
}
