// SPDX-License-Identifier: Apache-2.0

package memfs_test

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/ostendorf-cloud/static-server/internal/memfs"
)

// tree writes a directory with files, a hidden file and links of every kind, next to a file that
// lies outside of it.
func tree(t *testing.T) (dir string, links bool) {
	t.Helper()
	parent := t.TempDir()
	dir = filepath.Join(parent, "site")
	for name, content := range map[string]string{
		"index.html": "<p>home</p>", "docs/page.html": "<p>page</p>", "docs/deep/a.txt": "a",
		".env": "SECRET-DOT", ".git/config": "SECRET-DOT", "empty/.keep": "",
	} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(parent, "outside.txt"), []byte("SECRET-OUTSIDE"), 0o600); err != nil {
		t.Fatal(err)
	}
	links = true
	for name, target := range map[string]string{
		"alias.html": "index.html", "docs/up.html": "../index.html", "chain": "alias.html", "dirlink": "docs",
		"out.txt": "../outside.txt", "abs.txt": filepath.Join(parent, "outside.txt"), "self": "self", "a": "b", "b": "a",
		"gone": "nothing", "up": "..", "through": "dirlink/page.html",
	} {
		if err := os.Symlink(target, filepath.Join(dir, filepath.FromSlash(name))); err != nil {
			links = false
		}
	}
	return dir, links
}

func copyOf(t *testing.T, dir string, skip func(string) bool) *memfs.FS {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	files, err := memfs.Copy(root.FS(), 0, skip)
	if err != nil {
		t.Fatalf("Copy: %v", err)
	}
	return files
}

func TestTheCopyKeepsWhatWasOnDisk(t *testing.T) {
	t.Parallel()
	dir, links := tree(t)
	files := copyOf(t, dir, nil)

	// The disk changes after the copy: a file is written, one is removed, one is new.
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("<p>changed</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "docs", "page.html")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"index.html": "<p>home</p>", "docs/page.html": "<p>page</p>", "docs/deep/a.txt": "a"} {
		if data, err := fs.ReadFile(files, name); err != nil || string(data) != want {
			t.Errorf("ReadFile(%s) = %q, %v, want %q", name, data, err, want)
		}
	}
	if _, err := fs.ReadFile(files, "new.txt"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a file that came after the copy: %v", err)
	}
	// A tree without broken links passes the test of the standard library for a file system.
	plain, err := memfs.Copy(fstest.MapFS{
		"index.html": {Data: []byte("x")}, "docs/page.html": {Data: []byte("y")}, "docs/deep/a.txt": {}, "empty/.keep": {},
	}, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := fstest.TestFS(plain, "index.html", "docs/page.html", "docs/deep/a.txt", "empty/.keep"); err != nil {
		t.Errorf("the copy is no proper file system:\n%v", err)
	}
	if !links {
		t.Log("this system makes no links: the links were not there")
		return
	}
	for name, want := range map[string]string{"alias.html": "<p>home</p>", "docs/up.html": "<p>home</p>", "chain": "<p>home</p>"} {
		if data, err := fs.ReadFile(files, name); err != nil || string(data) != want {
			t.Errorf("ReadFile(%s) through a link = %q, %v, want %q", name, data, err, want)
		}
	}
	if entries, err := fs.ReadDir(files, "dirlink"); err != nil || len(entries) != 3 {
		t.Errorf("ReadDir through a link to a directory = %v, %v", entries, err)
	}
	// A link may lead through linked folders, and lie in one.
	for name, want := range map[string]string{
		"dirlink/page.html": "<p>page</p>", "through": "<p>page</p>", "dirlink/up.html": "<p>home</p>",
	} {
		if data, err := fs.ReadFile(files, name); err != nil || string(data) != want {
			t.Errorf("ReadFile(%s) through a linked folder = %q, %v, want %q", name, data, err, want)
		}
	}
	if info, err := fs.Lstat(files, "dirlink/up.html"); err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("Lstat(dirlink/up.html) = %v, %v, want a link", info, err)
	}
	// A link is kept as a link, and nothing outside the tree is read through one.
	if info, err := fs.Lstat(files, "out.txt"); err != nil || info.Mode()&fs.ModeSymlink == 0 {
		t.Errorf("Lstat(out.txt) = %v, %v, want a link", info, err)
	}
	if target, err := fs.ReadLink(files, "out.txt"); err != nil || filepath.ToSlash(target) != "../outside.txt" {
		t.Errorf("ReadLink(out.txt) = %q, %v", target, err)
	}
	for _, name := range []string{"out.txt", "abs.txt", "self", "a", "b", "gone", "up", "up/outside.txt", "self/x", "index.html/x", "alias.html/x", "../outside.txt", "/etc/passwd"} {
		data, err := fs.ReadFile(files, name)
		if err == nil || strings.Contains(string(data), "SECRET") {
			t.Errorf("ReadFile(%s) = %q, %v, want an error", name, data, err)
		}
		if f, err := files.Open(name); err == nil {
			_ = f.Close()
			t.Errorf("Open(%s) works", name)
		}
	}
}

func TestTheCopyLeavesOutWhatIsSkipped(t *testing.T) {
	t.Parallel()
	dir, _ := tree(t)
	files := copyOf(t, dir, func(name string) bool { return strings.HasPrefix(filepath.Base(name), ".") })
	for _, name := range []string{".env", ".git", ".git/config", "empty/.keep"} {
		if _, err := fs.Stat(files, name); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Stat(%s) = %v, want not exist", name, err)
		}
	}
	if entries, err := fs.ReadDir(files, "empty"); err != nil || len(entries) != 0 {
		t.Errorf("ReadDir(empty) = %v, %v", entries, err)
	}
	if _, err := fs.Stat(files, "index.html"); err != nil {
		t.Errorf("Stat(index.html): %v", err)
	}
}

func TestAnOpenFileReadsAndSeeks(t *testing.T) {
	t.Parallel()
	files, err := memfs.Copy(fstest.MapFS{"a.txt": {Data: []byte("0123456789")}}, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	f, err := files.Open("a.txt")
	if err != nil {
		t.Fatal(err)
	}
	seeker, ok := f.(io.ReadSeeker)
	if !ok {
		t.Fatal("an open file does not seek: a range request would read the whole file")
	}
	if _, err := seeker.Seek(7, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	rest, _ := io.ReadAll(seeker)
	if string(rest) != "789" {
		t.Errorf("after a seek to 7 the file reads %q", rest)
	}
	// The content that a reader gets is a copy: writing into it does not change the next read.
	data, _ := fs.ReadFile(files, "a.txt")
	data[0] = 'X'
	if again, _ := fs.ReadFile(files, "a.txt"); string(again) != "0123456789" {
		t.Errorf("a reader changed the copy: %q", again)
	}
}

func TestTheCopyHasBounds(t *testing.T) {
	t.Parallel()
	if _, err := memfs.Copy(fstest.MapFS{"a": {Data: []byte("12345")}, "b": {Data: []byte("67890")}}, 9, nil); !errors.Is(err, memfs.ErrTooLarge) {
		t.Errorf("ten bytes with a bound of nine: %v", err)
	}
	if _, err := memfs.Copy(fstest.MapFS{"a": {Data: []byte("12345")}, "b": {Data: []byte("67890")}}, 10, nil); err != nil {
		t.Errorf("ten bytes with a bound of ten: %v", err)
	}
	many := fstest.MapFS{}
	for i := range memfs.MaxEntries + 1 {
		many[fmt.Sprintf("f%d", i)] = &fstest.MapFile{}
	}
	if _, err := memfs.Copy(many, 0, nil); !errors.Is(err, memfs.ErrTooLarge) {
		t.Errorf("more entries than the bound: %v", err)
	}
}

func TestSizeCountsTheRegularFiles(t *testing.T) {
	t.Parallel()
	dir, _ := tree(t)
	files := copyOf(t, dir, func(name string) bool { return strings.HasPrefix(filepath.Base(name), ".") })
	// index.html, docs/page.html and docs/deep/a.txt, without links, folders and skipped names.
	want := int64(len("<p>home</p>") + len("<p>page</p>") + len("a"))
	if count, size := files.Size(); count != 3 || size != want {
		t.Errorf("Size = %d files, %d bytes, want 3 and %d", count, size, want)
	}
}

func TestReleaseEmptiesOnlyRegularFiles(t *testing.T) {
	t.Parallel()
	files, err := memfs.Copy(fstest.MapFS{
		"a.txt": {Data: []byte("aaa")}, "docs/b.txt": {Data: []byte("bb")}, "kept.txt": {Data: []byte("k")},
		"link": {Data: []byte("kept.txt"), Mode: fs.ModeSymlink},
	}, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	count, size := files.Size()
	files.Release("a.txt", "link", "docs", "unknown")
	if data, err := fs.ReadFile(files, "a.txt"); err != nil || len(data) != 0 {
		t.Errorf("a released file reads %q, %v, want an empty file", data, err)
	}
	if target, err := fs.ReadLink(files, "link"); err != nil || target != "kept.txt" {
		t.Errorf("ReadLink(link) = %q, %v", target, err)
	}
	for name, want := range map[string]string{"link": "k", "kept.txt": "k", "docs/b.txt": "bb"} {
		if data, err := fs.ReadFile(files, name); err != nil || string(data) != want {
			t.Errorf("ReadFile(%s) = %q, %v, want %q", name, data, err, want)
		}
	}
	if entries, err := fs.ReadDir(files, "docs"); err != nil || len(entries) != 1 {
		t.Errorf("ReadDir(docs) = %v, %v", entries, err)
	}
	if nowCount, nowSize := files.Size(); nowCount != count || nowSize != size {
		t.Errorf("Size after Release = %d, %d, want %d, %d", nowCount, nowSize, count, size)
	}
}
