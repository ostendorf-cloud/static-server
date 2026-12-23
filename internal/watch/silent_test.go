// SPDX-License-Identifier: Apache-2.0

package watch_test

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"testing/fstest"
	"time"

	"github.com/ostendorf-cloud/static-server/internal/watch"
)

// TestSnapshotSeesAChangeThatKeepsSizeAndTime writes a file again with the same size and sets
// its old modification time, as a tool can do. Size and time alone would miss it.
func TestSnapshotSeesAChangeThatKeepsSizeAndTime(t *testing.T) {
	t.Parallel()
	at := time.Unix(1_800_000_000, 0)
	// On every system: the content of a small file is part of the state.
	first, err := watch.Snapshot(fstest.MapFS{"index.html": {Data: []byte("<p>one</p>"), ModTime: at}})
	if err != nil {
		t.Fatal(err)
	}
	second, err := watch.Snapshot(fstest.MapFS{"index.html": {Data: []byte("<p>two</p>"), ModTime: at}})
	if err != nil || second == first {
		t.Errorf("a small file with other content, the same size and the same time is not seen (%v)", err)
	}

	// On a real directory, also for a file that is too large to be read on every look.
	dir := t.TempDir()
	for name, size := range map[string]int{"small.txt": 100, "large.bin": watch.MaxHashedFile + 1} {
		path := filepath.Join(dir, name)
		write := func(fill byte) {
			t.Helper()
			if err := os.WriteFile(path, bytes.Repeat([]byte{fill}, size), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chtimes(path, at, at); err != nil {
				t.Fatal(err)
			}
		}
		write('a')
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = root.Close() })
		before, err := watch.Snapshot(root.FS())
		if err != nil {
			t.Fatal(err)
		}
		if again, _ := watch.Snapshot(root.FS()); again != before {
			t.Fatalf("%s: two looks at the same files differ", name)
		}
		// A large file is seen through the time of its last change, which Linux and macOS have.
		if name == "large.bin" && runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
			continue
		}
		// The clock of that time can stand still for some milliseconds, so two writes in quick
		// succession can carry the same time. The write is repeated until the clock has moved.
		deadline := time.Now().Add(5 * time.Second)
		for {
			write('b')
			after, err := watch.Snapshot(root.FS())
			if err != nil {
				t.Fatal(err)
			}
			if after != before {
				break
			}
			if time.Now().After(deadline) {
				t.Errorf("%s: a write that keeps size and time is not seen", name)
				break
			}
			time.Sleep(time.Millisecond)
		}
	}
}
