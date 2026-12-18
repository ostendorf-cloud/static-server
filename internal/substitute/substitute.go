// SPDX-License-Identifier: Apache-2.0

// Package substitute writes the values an operator chose into the files of a
// site. A site is built once, with placeholders (package token). The server
// replaces them when it starts, in memory, before it computes the hashes of
// the policy and the validators of the files. The files on disk stay as built,
// so a read-only file system is enough.
//
// An element of an HTML document with an attribute that holds the placeholder
// of an empty variable is removed. A line of a text file with such a
// placeholder is removed. Anywhere else an empty variable becomes an empty
// string. A placeholder that is left in a file after the replacement is an
// error, so no placeholder reaches a browser or a crawler.
package substitute

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/html"

	"github.com/ostendorf-cloud/static-server/internal/token"
)

// AnyAttribute names the attribute of an element that stays while at least one
// of the variables in its value is set. Any other attribute with the
// placeholder of an empty variable removes the element at once.
const AnyAttribute = "data-ss-any"

const (
	// MaxFileBytes is the largest file the server substitutes.
	MaxFileBytes = 16 << 20
	// MinGzipBytes is the size under which a file is not compressed.
	MinGzipBytes = 256

	unicodeSlash = "\\" + "u002F"
)

// Extensions lists the files that may hold a placeholder.
var Extensions = map[string]bool{
	".html": true, ".js": true, ".mjs": true, ".css": true, ".json": true, ".map": true,
	".xml": true, ".txt": true, ".md": true, ".webmanifest": true, ".svg": true,
}

// voidElements have no end tag.
var voidElements = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true, "hr": true, "img": true,
	"input": true, "link": true, "meta": true, "source": true, "track": true, "wbr": true,
}

// Options is what the replacement needs.
type Options struct {
	// Values holds every variable by name, with "origin" for the public origin.
	Values map[string]string
	// BasePath is the base path, "" at the root of a host.
	BasePath string
	// OriginWithBase lists files in the root whose origin includes the base path.
	OriginWithBase map[string]bool
}

// File is one file after substitution.
type File struct {
	Data    []byte
	Gzip    []byte
	ModTime time.Time
	ETag    string
}

// Overlay is a file system with some files replaced by their substituted form.
type Overlay struct {
	base  fs.FS
	files map[string]*File
}

// Changed returns the substituted file with this name, if there is one.
func (o *Overlay) Changed(name string) (*File, bool) {
	f, ok := o.files[name]
	return f, ok
}

// Count returns the number of substituted files.
func (o *Overlay) Count() int { return len(o.files) }

type handle struct {
	*bytes.Reader
	name string
	file *File
}

func (h *handle) Stat() (fs.FileInfo, error) { return info{name: path.Base(h.name), file: h.file}, nil }
func (h *handle) Close() error               { return nil }

type info struct {
	name string
	file *File
}

func (i info) Name() string       { return i.name }
func (i info) Size() int64        { return int64(len(i.file.Data)) }
func (i info) Mode() fs.FileMode  { return 0o444 }
func (i info) ModTime() time.Time { return i.file.ModTime }
func (i info) IsDir() bool        { return false }
func (i info) Sys() any           { return nil }

// Open implements fs.FS.
func (o *Overlay) Open(name string) (fs.File, error) {
	if f, ok := o.files[name]; ok {
		return &handle{Reader: bytes.NewReader(f.Data), name: name, file: f}, nil
	}
	return o.base.Open(name)
}

// ReadDir implements fs.ReadDirFS. A substituted file keeps its name.
func (o *Overlay) ReadDir(name string) ([]fs.DirEntry, error) { return fs.ReadDir(o.base, name) }

// Stat implements fs.StatFS.
func (o *Overlay) Stat(name string) (fs.FileInfo, error) {
	if f, ok := o.files[name]; ok {
		return info{name: path.Base(name), file: f}, nil
	}
	return fs.Stat(o.base, name)
}

// Apply writes the values into every file below fsys that holds a placeholder
// and returns the resulting file system. It fails when a placeholder is left
// in any file.
func Apply(fsys fs.FS, o Options) (*Overlay, error) {
	out := &Overlay{base: fsys, files: map[string]*File{}}
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// A link is not followed: the server serves regular files only.
		if !d.Type().IsRegular() || !Extensions[strings.ToLower(path.Ext(name))] {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return fmt.Errorf("stat %s: %w", name, err)
		}
		if fi.Size() > MaxFileBytes {
			return fmt.Errorf("%s: larger than %d bytes", name, MaxFileBytes)
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		if !token.Present(data) {
			return nil
		}
		changed, err := Content(name, data, o)
		if err != nil {
			return err
		}
		if left := token.Leftover(changed); left != "" {
			return fmt.Errorf("%s: the placeholder %q is left after substitution: the build wrote a placeholder that the manifest does not declare", name, left)
		}
		sum := sha256.Sum256(changed)
		out.files[name] = &File{
			Data: changed, Gzip: compress(changed), ModTime: fi.ModTime(), ETag: hex.EncodeToString(sum[:12]),
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("write the settings into the files: %w", err)
	}
	return out, nil
}

// compress returns the gzip form of data when it is worth it, or nil.
func compress(data []byte) []byte {
	if len(data) < MinGzipBytes {
		return nil
	}
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil
	}
	if _, err := zw.Write(data); err != nil {
		return nil
	}
	if err := zw.Close(); err != nil || buf.Len() >= len(data) {
		return nil
	}
	return buf.Bytes()
}

// Content returns the content of one file with the values written in. The name
// decides the rules: HTML loses elements, text loses lines.
func Content(name string, data []byte, o Options) ([]byte, error) {
	ext := strings.ToLower(path.Ext(name))
	empty := emptyTokens(o.Values)
	switch {
	case ext == ".html" && len(empty) > 0:
		var err error
		if data, err = removeElements(data, empty); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	case ext == ".txt" || ext == ".md":
		data = removeLines(data, empty)
	}
	// A build may write the base path twice: a sitemap module adds it to an address that has it.
	text := string(data)
	for _, slash := range []string{"/", unicodeSlash, `\/`} {
		tok := strings.ReplaceAll(token.Base, "/", slash)
		text = strings.ReplaceAll(text, tok+tok, tok)
	}
	// The pairs that come first win when two match at the same place. An address that is the origin
	// and the bare base path is the origin and the path, at the root of a host just the origin.
	origin := o.Values[token.NameOrigin]
	if o.OriginWithBase[path.Base(name)] && path.Dir(name) == "." {
		origin += o.BasePath
	}
	originAndBase := token.Value(token.NameOrigin) + token.Base
	pairs := []string{originAndBase, origin + o.BasePath}
	pairs = appendEscaped(pairs, originAndBase, origin+o.BasePath)
	for key, v := range o.Values {
		if key == token.NameOrigin {
			v = origin
		}
		pairs = append(pairs, token.Value(key), v)
		pairs = appendEscaped(pairs, token.Value(key), v)
	}
	// A base path followed by a slash is the path and the slash. A bare one is the path, or a slash at
	// the root of a host: an attribute that holds only the base path must not become empty.
	bare := o.BasePath
	if bare == "" {
		bare = "/"
	}
	pairs = append(pairs, token.Base+"/", o.BasePath+"/")
	pairs = appendEscaped(pairs, token.Base+"/", o.BasePath+"/")
	pairs = append(pairs, token.Base, bare)
	pairs = appendEscaped(pairs, token.Base, bare)
	return []byte(strings.NewReplacer(pairs...).Replace(text)), nil
}

// appendEscaped adds the pair in the two forms in which a build writes a slash
// inside a string: a payload writes /, JSON may write \/.
func appendEscaped(pairs []string, from, to string) []string {
	for _, escape := range []string{unicodeSlash, `\/`} {
		pairs = append(pairs, strings.ReplaceAll(from, "/", escape), strings.ReplaceAll(to, "/", escape))
	}
	return pairs
}

// emptyTokens lists the placeholders of the variables that are empty.
func emptyTokens(values map[string]string) []string {
	var out []string
	for key, v := range values {
		if v == "" && key != token.NameOrigin {
			out = append(out, token.Value(key))
		}
	}
	slices.Sort(out)
	return out
}

func containsAny(s string, tokens []string) bool {
	for _, t := range tokens {
		if strings.Contains(s, t) {
			return true
		}
	}
	return false
}

// removeLines drops every line that holds a placeholder of an empty variable.
func removeLines(data []byte, empty []string) []byte {
	if len(empty) == 0 {
		return data
	}
	lines := strings.SplitAfter(string(data), "\n")
	kept := lines[:0]
	for _, line := range lines {
		if !containsAny(line, empty) {
			kept = append(kept, line)
		}
	}
	return []byte(strings.Join(kept, ""))
}

// removeElements drops every element of an HTML document that has an
// attribute value with the placeholder of an empty variable, with its content.
func removeElements(data []byte, empty []string) ([]byte, error) {
	if !containsAny(string(data), empty) {
		return data, nil
	}
	var out bytes.Buffer
	z := html.NewTokenizer(bytes.NewReader(data))
	skipping, depth := "", 0
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			if err := z.Err(); !errors.Is(err, io.EOF) {
				return nil, fmt.Errorf("parse html: %w", err)
			}
			return out.Bytes(), nil
		}
		raw := z.Raw()
		if skipping != "" {
			name, _ := z.TagName()
			switch {
			case tt == html.StartTagToken && string(name) == skipping:
				depth++
			case tt == html.EndTagToken && string(name) == skipping:
				depth--
				if depth == 0 {
					skipping = ""
				}
			}
			continue
		}
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			out.Write(raw)
			continue
		}
		// The raw bytes are only valid until the next call, and TagAttr moves on.
		rawCopy := bytes.Clone(raw)
		name, hasAttr := z.TagName()
		tag := string(name)
		hit := false
		for hasAttr {
			var key, val []byte
			key, val, hasAttr = z.TagAttr()
			if string(key) == AnyAttribute {
				// The element stays while one of the variables it names is set. The attribute
				// names the placeholders, for example data-ss-any="https://__ss_a__.invalid ...".
				fields := strings.Fields(string(val))
				all := len(fields) > 0
				for _, field := range fields {
					all = all && containsAny(field, empty)
				}
				hit = hit || all
			} else if containsAny(string(val), empty) {
				hit = true
			}
		}
		if !hit {
			out.Write(rawCopy)
			continue
		}
		if tt == html.StartTagToken && !voidElements[tag] {
			skipping, depth = tag, 1
		}
	}
}
