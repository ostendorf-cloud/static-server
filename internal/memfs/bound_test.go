// SPDX-License-Identifier: Apache-2.0

package memfs_test

import (
	"errors"
	"io"
	"io/fs"
	"testing"
	"testing/fstest"

	"github.com/ostendorf-cloud/static-server/internal/memfs"
)

// growing is a file system whose files hold more bytes than their information says, as a file
// does that is written while the server reads it.
type growing struct {
	fstest.MapFS
	extra int
	reads *int
}

type growingFile struct {
	fs.File
	rest  int
	reads *int
}

func (g growing) Open(name string) (fs.File, error) {
	f, err := g.MapFS.Open(name)
	if err != nil {
		return nil, err
	}
	if info, err := f.Stat(); err == nil && info.Mode().IsRegular() {
		return &growingFile{File: f, rest: g.extra, reads: g.reads}, nil
	}
	return f, nil
}

func (f *growingFile) Read(p []byte) (int, error) {
	n, err := f.File.Read(p)
	*f.reads += n
	if errors.Is(err, io.EOF) && f.rest > 0 {
		more := min(len(p)-n, f.rest)
		for i := range more {
			p[n+i] = 'x'
		}
		f.rest -= more
		*f.reads += more
		return n + more, nil
	}
	return n, err
}

func TestTheBoundIsCheckedBeforeAFileIsRead(t *testing.T) {
	t.Parallel()
	reads := 0
	files := growing{MapFS: fstest.MapFS{"a.bin": {Data: make([]byte, 1000)}, "b.bin": {Data: make([]byte, 1000)}}, reads: &reads}
	if _, err := memfs.Copy(files, 1500, nil); !errors.Is(err, memfs.ErrTooLarge) {
		t.Fatalf("2000 bytes with a bound of 1500: %v", err)
	}
	if reads > 1000 {
		t.Errorf("the copy read %d bytes: the file over the bound was read before it was refused", reads)
	}
}

func TestAFileThatGrowsCannotPassTheBound(t *testing.T) {
	t.Parallel()
	reads := 0
	files := growing{MapFS: fstest.MapFS{"a.bin": {Data: make([]byte, 100)}}, extra: 1 << 20, reads: &reads}
	if _, err := memfs.Copy(files, 1000, nil); !errors.Is(err, memfs.ErrTooLarge) {
		t.Fatalf("a file that grows past the bound: %v", err)
	}
	if reads > 2000 {
		t.Errorf("the copy read %d bytes of a file with a bound of 1000", reads)
	}
	// Inside the bound the bytes that came after the listing are part of the copy.
	reads = 0
	files.extra = 50
	copied, err := memfs.Copy(files, 1000, nil)
	if err != nil {
		t.Fatal(err)
	}
	if data, _ := fs.ReadFile(copied, "a.bin"); len(data) != 150 {
		t.Errorf("the copy holds %d bytes, want 150", len(data))
	}
}

// TestAFileThatIsNoFileAnyMoreIsLeftOut lists an entry as a regular file and opens it as
// something else, as happens when a file is replaced between the listing and the read.
func TestAFileThatIsNoFileAnyMoreIsLeftOut(t *testing.T) {
	t.Parallel()
	files := replaced{MapFS: fstest.MapFS{"index.html": {Data: []byte("x")}, "swapped": {Data: []byte("y")}}}
	copied, err := memfs.Copy(files, 1000, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fs.Stat(copied, "swapped"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("an entry that opened as a pipe is part of the copy: %v", err)
	}
	if data, _ := fs.ReadFile(copied, "index.html"); string(data) != "x" {
		t.Errorf("index.html = %q", data)
	}
}

// replaced opens the entry "swapped" as a pipe that would never end.
type replaced struct{ fstest.MapFS }

type pipeFile struct{ fs.File }

type pipeInfo struct{ fs.FileInfo }

func (pipeInfo) Mode() fs.FileMode { return fs.ModeNamedPipe | 0o600 }

func (p pipeFile) Stat() (fs.FileInfo, error) {
	info, err := p.File.Stat()
	return pipeInfo{info}, err
}

func (pipeFile) Read([]byte) (int, error) { panic("the copy reads from a pipe") }

func (r replaced) Open(name string) (fs.File, error) {
	f, err := r.MapFS.Open(name)
	if err == nil && name == "swapped" {
		return pipeFile{f}, nil
	}
	return f, err
}
