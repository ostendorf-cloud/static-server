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
	"regexp"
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
	// Replaced is called with the name of each file once its substituted form is kept. Nothing
	// reads the original after that. It may be nil.
	Replaced func(name string)
}

// File is one file after substitution.
type File struct {
	Data    []byte
	Gzip    []byte
	ModTime time.Time
	ETag    string
	// GzipETag is the hash of Gzip, "" without one.
	GzipETag string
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
// and returns the resulting file system. It reads every regular file once, in
// chunks, and fails when a placeholder is in a file of a type that it does not
// substitute, when a file that holds one is larger than MaxFileBytes, and when a
// placeholder is left in any file after the replacement.
func Apply(fsys fs.FS, o Options) (*Overlay, error) {
	out := &Overlay{base: fsys, files: map[string]*File{}}
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// A hidden folder is not served, so it is not read either. The folders of a Kubernetes
		// mount and .well-known are the exceptions.
		if d.IsDir() && name != "." && strings.HasPrefix(d.Name(), ".") && d.Name() != ".well-known" &&
			!strings.HasPrefix(d.Name(), "..") {
			return fs.SkipDir
		}
		// A link is not followed here: the server resolves links at start and names their target.
		if !d.Type().IsRegular() {
			return nil
		}
		hit, escaped, err := scan(fsys, name)
		if err != nil {
			return fmt.Errorf("scan %s: %w", name, err)
		}
		if !hit && !escaped {
			return nil
		}
		ext := strings.ToLower(path.Ext(name))
		if !Extensions[ext] {
			// A precompressed copy may hold bytes of a placeholder by chance. The server never
			// serves the copy of a file that it changed.
			if hit && ext != ".gz" && ext != ".br" && ext != ".zst" {
				return fmt.Errorf("%s: the file holds a placeholder, but the server does not substitute files of this type: use one of %s", name, extensionList())
			}
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return fmt.Errorf("stat %s: %w", name, err)
		}
		if fi.Size() > MaxFileBytes {
			return fmt.Errorf("%s: the file holds a placeholder and is larger than %d bytes", name, MaxFileBytes)
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		changed, err := Content(name, data, o)
		if err != nil {
			return err
		}
		if left := token.Leftover(changed); left != "" {
			return fmt.Errorf("%s: the placeholder %q is left after substitution: the build wrote a placeholder that the manifest does not declare", name, left)
		}
		changed = token.Unescape(changed)
		file := &File{Data: changed, Gzip: compress(changed), ModTime: fi.ModTime(), ETag: hash(changed)}
		if file.Gzip != nil {
			file.GzipETag = hash(file.Gzip)
		}
		out.files[name] = file
		if o.Replaced != nil {
			o.Replaced(name)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("write the settings into the files: %w", err)
	}
	return out, nil
}

// hash is the validator of the bytes of a file.
func hash(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:12])
}

func extensionList() string {
	names := make([]string, 0, len(Extensions))
	for ext := range Extensions {
		names = append(names, ext)
	}
	slices.Sort(names)
	return strings.Join(names, " ")
}

// scan reads a file in chunks and reports whether it holds a placeholder and whether it holds the
// escape of a literal marker. It keeps a tail of each chunk, so a marker on a boundary is found.
func scan(fsys fs.FS, name string) (hit, escaped bool, err error) {
	f, err := fsys.Open(name)
	if err != nil {
		return false, false, err
	}
	defer func() { _ = f.Close() }()
	const overlap = 12
	buf := make([]byte, 64<<10+overlap)
	kept := 0
	for {
		n, err := f.Read(buf[kept:])
		window := buf[:kept+n]
		if token.HasPlaceholder(window) {
			hit = true
		}
		if token.HasEscape(window) {
			escaped = true
		}
		if hit && escaped {
			return hit, escaped, nil
		}
		kept = min(overlap, len(window))
		copy(buf, window[len(window)-kept:])
		if err != nil {
			if errors.Is(err, io.EOF) {
				return hit, escaped, nil
			}
			return hit, escaped, err
		}
	}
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
//
// A literal marker, written with an asterisk (token.Escape), stays in the result as a sentinel
// until Apply has checked for left placeholders and called token.Unescape.
func Content(name string, data []byte, o Options) ([]byte, error) {
	if token.HasSentinel(data) {
		return nil, fmt.Errorf("%s: the file holds a byte sequence that the server keeps for itself", name)
	}
	data = token.Escape(data)
	ext := strings.ToLower(path.Ext(name))
	if ext == ".html" {
		if err := checkAttributes(data); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
	}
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

// optionalEnd lists the elements whose end tag HTML lets an author leave out. An element that is
// removed must have a certain extent, so these are removed only when nothing inside could end
// them early.
var optionalEnd = set("p", "li", "dd", "dt", "tr", "td", "th", "thead", "tbody", "tfoot", "option",
	"optgroup", "caption", "colgroup", "rt", "rp", "body", "head", "html")

// impliedClosers lists the start tags that end an open element with an optional end tag.
var impliedClosers = set("address", "article", "aside", "blockquote", "center", "details", "dialog", "dir",
	"div", "dl", "fieldset", "figcaption", "figure", "footer", "header", "hgroup", "main", "menu", "nav",
	"ol", "p", "search", "section", "summary", "ul", "h1", "h2", "h3", "h4", "h5", "h6", "pre", "listing",
	"form", "li", "dd", "dt", "table", "hr", "tr", "td", "th", "thead", "tbody", "tfoot", "option",
	"optgroup", "caption", "colgroup", "rt", "rp")

func set(names ...string) map[string]bool {
	out := make(map[string]bool, len(names))
	for _, n := range names {
		out[n] = true
	}
	return out
}

// quoted matches an attribute value in quotes.
var quoted = regexp.MustCompile(`"[^"]*"|'[^']*'`)

// checkAttributes fails when a placeholder stands in a tag outside a quoted attribute value: in an
// unquoted value or in a name. A value with a space would then add attributes of its own.
func checkAttributes(data []byte) error {
	z := html.NewTokenizer(bytes.NewReader(data))
	for {
		switch z.Next() {
		case html.ErrorToken:
			if err := z.Err(); !errors.Is(err, io.EOF) {
				return fmt.Errorf("parse html: %w", err)
			}
			return nil
		case html.StartTagToken, html.SelfClosingTagToken:
			raw := z.Raw()
			if !token.HasPlaceholder(raw) {
				continue
			}
			if rest := quoted.ReplaceAll(raw, nil); token.HasPlaceholder(rest) {
				return fmt.Errorf("a placeholder stands in the tag %q outside a quoted attribute value: put the value in quotes", abbreviate(raw))
			}
		case html.TextToken, html.EndTagToken, html.CommentToken, html.DoctypeToken:
			// Only a start tag can hold a placeholder in an attribute.
		}
	}
}

func abbreviate(raw []byte) string {
	if len(raw) > 60 {
		return string(raw[:60]) + "..."
	}
	return string(raw)
}

// removeElements drops every element of an HTML document that has an
// attribute value with the placeholder of an empty variable, with its content.
// It fails when the extent of an element is not certain: when the document ends
// inside it, or when an element with an optional end tag holds a tag that
// would end it early.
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
			if skipping != "" {
				return nil, fmt.Errorf("the element <%s> to remove has no end tag before the end of the document: write the end tag", skipping)
			}
			return out.Bytes(), nil
		}
		raw := z.Raw()
		if skipping != "" {
			name, _ := z.TagName()
			switch {
			case tt == html.StartTagToken && string(name) == skipping:
				if optionalEnd[skipping] {
					return nil, fmt.Errorf("the element <%s> to remove holds another <%s>, which would end it early: write the end tags or use an element with a required end tag", skipping, skipping)
				}
				depth++
			case tt == html.StartTagToken && optionalEnd[skipping] && impliedClosers[string(name)]:
				return nil, fmt.Errorf("the element <%s> to remove holds <%s>, which would end it early: wrap its content in an element with a required end tag", skipping, name)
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
				// names the placeholders, for example data-ss-any="a placeholder ...".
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
