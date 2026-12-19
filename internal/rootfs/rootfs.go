// SPDX-License-Identifier: Apache-2.0

// Package rootfs is the file system of an opened directory for code that reads
// every file of it. It opens a file without waiting: a pipe that appears in the
// directory would make an ordinary open wait for a writer for ever. The reader
// then checks the type of the opened file and reads only a regular one.
package rootfs

import (
	"io/fs"
	"os"
)

// rootFS opens through the root of the directory, so no name leaves it.
type rootFS struct {
	root  *os.Root
	inner fs.FS
}

// Of returns the file system of an opened directory.
func Of(root *os.Root) fs.FS { return rootFS{root: root, inner: root.FS()} }

func (r rootFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	return r.root.OpenFile(name, os.O_RDONLY|nonBlocking, 0)
}

func (r rootFS) ReadDir(name string) ([]fs.DirEntry, error) { return fs.ReadDir(r.inner, name) }
func (r rootFS) Stat(name string) (fs.FileInfo, error)      { return fs.Stat(r.inner, name) }
func (r rootFS) Lstat(name string) (fs.FileInfo, error)     { return fs.Lstat(r.inner, name) }
func (r rootFS) ReadLink(name string) (string, error)       { return fs.ReadLink(r.inner, name) }
