// SPDX-License-Identifier: Apache-2.0

// Package memfs holds the files of a site in memory. The server reads a site
// once and serves from that copy, so a file that changes on disk while the
// server runs never reaches a visitor: what was checked at start is what is
// served.
package memfs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// MaxEntries bounds the files and directories of one copy, so a huge or endless tree cannot keep
// the server busy.
const MaxEntries = 200_000

// maxLinks is how many links one path may pass through.
const maxLinks = 40

// ErrTooLarge says that a tree has more entries or bytes than a copy may hold.
var ErrTooLarge = errors.New("the site directory is too large")

// node is one file, directory or link.
type node struct {
	name    string
	mode    fs.FileMode
	modTime time.Time
	// data is the content of a file, or the target of a link.
	data []byte
	// children are the entries of a directory, sorted by name.
	children []*node
}

func (n *node) Name() string               { return path.Base(n.name) }
func (n *node) Size() int64                { return int64(len(n.data)) }
func (n *node) Mode() fs.FileMode          { return n.mode }
func (n *node) ModTime() time.Time         { return n.modTime }
func (n *node) IsDir() bool                { return n.mode.IsDir() }
func (n *node) Sys() any                   { return nil }
func (n *node) Type() fs.FileMode          { return n.mode.Type() }
func (n *node) Info() (fs.FileInfo, error) { return n, nil }

// FS is a copy of a directory tree in memory. After Copy only Release changes it.
type FS struct {
	nodes map[string]*node
	files int
	bytes int64
}

// Size returns the number of regular files that Copy read, and their bytes. Release does not
// change it.
func (m *FS) Size() (files int, bytes int64) { return m.files, m.bytes }

// Release gives back the content of regular files that nobody reads any more. Such a file stays
// in the tree and is empty. A name that is no regular file is left alone. It must not run while
// another goroutine reads the copy.
func (m *FS) Release(names ...string) {
	for _, name := range names {
		if n := m.nodes[name]; n != nil && n.mode.IsRegular() {
			n.data = nil
		}
	}
}

// Copy reads the files, directories and links below fsys into memory. A link is copied as a
// link, and nothing it points to outside the tree is read. maxBytes bounds the content of all
// files together, and 0 means no bound. An entry that skip reports is left out, with everything
// below it, and nil skips nothing.
func Copy(fsys fs.FS, maxBytes int64, skip func(name string) bool) (*FS, error) {
	m := &FS{nodes: map[string]*node{".": {name: ".", mode: fs.ModeDir | 0o555}}}
	var total int64
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == "." {
			return nil
		}
		if skip != nil && skip(name) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if len(m.nodes) > MaxEntries {
			return fmt.Errorf("%w: more than %d entries", ErrTooLarge, MaxEntries)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		n := &node{name: name, mode: info.Mode(), modTime: info.ModTime()}
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			target, err := fs.ReadLink(fsys, name)
			if err != nil {
				return err
			}
			n.data = []byte(target)
		case d.Type().IsRegular():
			data, regular, err := readRegular(fsys, name, maxBytes, total)
			if err != nil {
				return err
			}
			if !regular {
				// The file became something else since the directory was listed.
				return nil
			}
			n.data = data
			total += int64(len(data))
			m.files++
		case !d.IsDir():
			// A device, a pipe or a socket is no part of a site.
			return nil
		}
		m.nodes[name] = n
		parent := m.nodes[path.Dir(name)]
		parent.children = append(parent.children, n)
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read the site directory into memory: %w", err)
	}
	for _, n := range m.nodes {
		slices.SortFunc(n.children, func(a, b *node) int { return strings.Compare(a.name, b.name) })
	}
	m.bytes = total
	return m, nil
}

// readRegular reads one file for Copy. used is what the copy holds already, and maxBytes bounds
// the copy, with 0 for no bound.
//
// The type and the size are those of the opened file, not of the listing: a file can be replaced
// between the two. A file that is no regular file any more is reported and not read, so a pipe
// or a device cannot hold the start. The size is checked before any byte is read, and the read
// itself stops at the bound, so a file that grows cannot pass it either.
func readRegular(fsys fs.FS, name string, maxBytes, used int64) (data []byte, regular bool, err error) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return nil, false, err
	}
	if !info.Mode().IsRegular() {
		return nil, false, nil
	}
	tooLarge := fmt.Errorf("%w: more than %d bytes", ErrTooLarge, maxBytes)
	if maxBytes <= 0 {
		data, err = io.ReadAll(f)
		return data, true, err
	}
	left := maxBytes - used
	if info.Size() > left {
		return nil, false, tooLarge
	}
	// The last read of a buffer wants room of bytes.MinRead, else the buffer grows to twice its size.
	data = make([]byte, 0, info.Size()+bytes.MinRead)
	buffer := bytes.NewBuffer(data)
	if _, err := io.Copy(buffer, io.LimitReader(f, left+1)); err != nil {
		return nil, false, err
	}
	if int64(buffer.Len()) > left {
		return nil, false, tooLarge
	}
	return buffer.Bytes(), true, nil
}

func notExist(op, name string) error {
	return &fs.PathError{Op: op, Path: name, Err: fs.ErrNotExist}
}

// find finds the node of a name. It follows every link on the way, and with last also one at the
// end. A link is followed only inside the tree.
func (m *FS) find(op, name string, last bool) (*node, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: op, Path: name, Err: fs.ErrInvalid}
	}
	n, pending, links := m.nodes["."], strings.Split(name, "/"), 0
	for len(pending) > 0 {
		next := m.nodes[path.Join(n.name, pending[0])]
		if next == nil {
			return nil, notExist(op, name)
		}
		pending = pending[1:]
		if next.mode&fs.ModeSymlink == 0 || (len(pending) == 0 && !last) {
			n = next
			continue
		}
		// The target is kept as the system wrote it. Windows writes backslashes and drives.
		target := string(next.data)
		if links++; links > maxLinks || filepath.IsAbs(target) || filepath.VolumeName(target) != "" {
			return nil, notExist(op, name)
		}
		if target = filepath.ToSlash(target); path.IsAbs(target) {
			return nil, notExist(op, name)
		}
		target = path.Join(path.Dir(next.name), target)
		if !fs.ValidPath(target) {
			return nil, notExist(op, name)
		}
		n, pending = m.nodes["."], append(strings.Split(target, "/"), pending...)
	}
	return n, nil
}

// Open opens a file or a directory. A link is followed inside the tree.
func (m *FS) Open(name string) (fs.File, error) {
	n, err := m.find("open", name, true)
	if err != nil {
		return nil, err
	}
	if n.IsDir() {
		return &dir{node: n}, nil
	}
	return &file{node: n, Reader: bytes.NewReader(n.data)}, nil
}

// ReadFile returns a copy of the content of a file.
func (m *FS) ReadFile(name string) ([]byte, error) {
	n, err := m.find("read", name, true)
	if err != nil {
		return nil, err
	}
	if n.IsDir() {
		return nil, &fs.PathError{Op: "read", Path: name, Err: errors.New("is a directory")}
	}
	return bytes.Clone(n.data), nil
}

// Stat describes a file and follows a link.
func (m *FS) Stat(name string) (fs.FileInfo, error) { return m.find("stat", name, true) }

// Lstat describes a file and does not follow a link.
func (m *FS) Lstat(name string) (fs.FileInfo, error) { return m.find("lstat", name, false) }

// ReadLink returns the target of a link.
func (m *FS) ReadLink(name string) (string, error) {
	n, err := m.find("readlink", name, false)
	if err != nil {
		return "", err
	}
	if n.mode&fs.ModeSymlink == 0 {
		return "", &fs.PathError{Op: "readlink", Path: name, Err: fs.ErrInvalid}
	}
	return string(n.data), nil
}

// ReadDir lists a directory, sorted by name.
func (m *FS) ReadDir(name string) ([]fs.DirEntry, error) {
	n, err := m.find("readdir", name, true)
	if err != nil {
		return nil, err
	}
	if !n.IsDir() {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: errors.New("not a directory")}
	}
	entries := make([]fs.DirEntry, len(n.children))
	for i, child := range n.children {
		entries[i] = child
	}
	return entries, nil
}

// file is an open file. It reads and seeks in the copy.
type file struct {
	node *node
	*bytes.Reader
}

func (f *file) Stat() (fs.FileInfo, error) { return f.node, nil }
func (f *file) Close() error               { return nil }

// dir is an open directory.
type dir struct {
	node *node
	next int
}

func (d *dir) Stat() (fs.FileInfo, error) { return d.node, nil }
func (d *dir) Close() error               { return nil }
func (d *dir) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: d.node.name, Err: errors.New("is a directory")}
}

func (d *dir) ReadDir(count int) ([]fs.DirEntry, error) {
	rest := d.node.children[d.next:]
	if count > 0 && len(rest) > count {
		rest = rest[:count]
	}
	if count > 0 && len(rest) == 0 {
		return nil, io.EOF
	}
	d.next += len(rest)
	entries := make([]fs.DirEntry, len(rest))
	for i, child := range rest {
		entries[i] = child
	}
	return entries, nil
}
