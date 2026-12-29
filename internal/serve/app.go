// SPDX-License-Identifier: Apache-2.0

// Package serve is the file server: it serves the files of a site read-only,
// with the security headers, the cache rules and the policy of each document.
package serve

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"mime"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ostendorf-cloud/static-server/internal/csp"
	"github.com/ostendorf-cloud/static-server/internal/settings"
	"github.com/ostendorf-cloud/static-server/internal/substitute"
)

const (
	cacheImmutable  = "public, max-age=31536000, immutable"
	cacheRevalidate = "no-cache"
	cacheNoStore    = "no-store"

	indexName      = "index.html"
	notFoundName   = "404.html"
	wellKnownDir   = ".well-known"
	headerEncoding = "Content-Encoding"
)

// contentTypes covers the types a build ships. The system table of types is
// missing in an image without files, so the common ones are listed here.
var contentTypes = map[string]string{
	".html":        "text/html; charset=utf-8",
	".js":          "text/javascript; charset=utf-8",
	".mjs":         "text/javascript; charset=utf-8",
	".css":         "text/css; charset=utf-8",
	".json":        "application/json",
	".map":         "application/json",
	".webmanifest": "application/manifest+json",
	".svg":         "image/svg+xml",
	".vcf":         "text/vcard; charset=utf-8",
	".txt":         "text/plain; charset=utf-8",
	".xml":         "application/xml",
	".png":         "image/png",
	".jpg":         "image/jpeg",
	".jpeg":        "image/jpeg",
	".gif":         "image/gif",
	".webp":        "image/webp",
	".avif":        "image/avif",
	".ico":         "image/x-icon",
	".woff":        "font/woff",
	".woff2":       "font/woff2",
	".ttf":         "font/ttf",
	".wasm":        "application/wasm",
	".md":          "text/markdown; charset=utf-8",
}

// compressible lists the extensions whose files have a precompressed copy or a copy made at start.
var compressible = map[string]bool{
	".html": true, ".js": true, ".mjs": true, ".css": true, ".json": true,
	".map": true, ".webmanifest": true, ".svg": true, ".txt": true, ".xml": true,
	".md": true,
}

// App serves one site.
type App struct {
	fsys       fs.FS
	overlay    *substitute.Overlay
	spa        bool
	basePath   string
	view       *view
	wellKnown  map[string]bool
	immutable  []string
	revalidate []string
	noStore    []string
	configPath string
	configBody []byte
	configETag string
	baseCSP    string
	documents  map[string]csp.Document
	// etags maps the real name of every file that may be served, precompressed copies included,
	// to the tag of its bytes, without quotes.
	etags map[string]string
}

// Summary says what NewApp found, for the log and for `check`.
type Summary struct {
	Documents   int
	Substituted int
	// OwnStylesOnly counts the documents whose policy cannot hold the inline styles of the whole site.
	OwnStylesOnly int
}

// NewApp reads the files below fsys once. It writes the settings into the
// files that hold a placeholder, parses every HTML document for inline code
// and builds its policy, and generates the runtime configuration file. The
// root must hold an index.html. It fails when a placeholder is left in a file.
func NewApp(fsys fs.FS, s settings.Settings) (*App, error) {
	v, err := buildView(fsys, s.WellKnown, s.Private, s.Withheld)
	if err != nil {
		return nil, fmt.Errorf("read the site directory: %w", err)
	}
	if _, ok := v.files[indexName]; !ok {
		return nil, fmt.Errorf("the site directory needs an %s that is a regular file inside the directory", indexName)
	}
	over, err := substitute.Apply(fsys, substitute.Options{
		Values: s.Values, BasePath: s.BasePath, OriginWithBase: s.OriginWithBase, Replaced: release(fsys),
	})
	if err != nil {
		return nil, fmt.Errorf("prepare the files: %w", err)
	}
	options := csp.Options{
		Connect: s.CSP.Connect, Img: s.CSP.Img, WASM: s.CSP.WASM, StyleAttributes: s.CSP.StyleAttributes,
	}
	docs, err := csp.Documents(over, options, func(name string) bool { return v.targets[name] })
	if err != nil {
		return nil, fmt.Errorf("prepare the files: %w", err)
	}
	app := &App{
		fsys:       over,
		overlay:    over,
		spa:        s.SPA,
		basePath:   s.BasePath,
		view:       v,
		wellKnown:  s.WellKnown,
		immutable:  s.Immutable,
		revalidate: s.Revalidate,
		noStore:    s.NoStore,
		baseCSP:    csp.Policy(options, csp.Hashes{}),
		documents:  docs,
	}
	if err := app.verifyCompanions(); err != nil {
		return nil, fmt.Errorf("prepare the files: %w", err)
	}
	if err := app.hashFiles(); err != nil {
		return nil, fmt.Errorf("prepare the files: %w", err)
	}
	if s.RuntimeConfigPath != "" {
		body, err := json.Marshal(s.RuntimeConfig)
		if err != nil {
			return nil, fmt.Errorf("encode %s: %w", s.RuntimeConfigPath, err)
		}
		body = append(body, '\n')
		sum := sha256.Sum256(body)
		app.configPath, app.configBody = s.RuntimeConfigPath, body
		app.configETag = `"` + hex.EncodeToString(sum[:8]) + `"`
	}
	return app, nil
}

// release returns the function that gives back the memory of a file that the settings changed, and
// of its precompressed copies: the server serves the substituted form and never the copies. It is
// nil for a file system that cannot give memory back.
func release(fsys fs.FS) func(name string) {
	held, ok := fsys.(interface{ Release(names ...string) })
	if !ok {
		return nil
	}
	return func(name string) {
		held.Release(name)
		for _, c := range companions {
			held.Release(name + c.suffix)
		}
	}
}

// hashFiles computes the tag of every file that may be served. The tag of a document and of a
// file that the settings changed is known already. Every other file is read once, so a tag
// changes with the bytes, also when the time and the size of a file stay.
func (a *App) hashFiles() error {
	a.etags = make(map[string]string, len(a.view.targets))
	for _, name := range slices.Sorted(maps.Keys(a.view.targets)) {
		if a.isStaleCompanion(name) {
			continue
		}
		if doc, ok := a.documents[name]; ok {
			a.etags[name] = doc.ETag
			continue
		}
		if changed, ok := a.overlay.Changed(name); ok {
			a.etags[name] = changed.ETag
			continue
		}
		etag, err := hashFile(a.fsys, name)
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		a.etags[name] = etag
	}
	return nil
}

// hashFile hashes a file through its reader, so a file in memory is not copied.
func hashFile(fsys fs.FS, name string) (string, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)[:12]), nil
}

// Summary reports what the app holds.
func (a *App) Summary() Summary {
	sum := Summary{Documents: len(a.documents), Substituted: a.overlay.Count()}
	for _, doc := range a.documents {
		if doc.OwnStylesOnly {
			sum.OwnStylesOnly++
		}
	}
	return sum
}

// BaseCSP is the policy of every answer that is not an HTML document.
func (a *App) BaseCSP() string { return a.baseCSP }

// ConfigPath is the path of the generated runtime file, or "".
func (a *App) ConfigPath() string { return a.configPath }

// ServeHTTP serves a GET or HEAD request. The caller checks the method.
func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodHead && r.Header.Get("Range") != "" {
		r = r.Clone(r.Context())
		r.Header.Del("Range")
	}
	if a.configPath != "" && cleanPath(r.URL.Path) == a.configPath {
		a.serveConfig(w, r)
		return
	}
	if target, ok := a.directory(r.URL.Path); ok {
		target += redirectQuery(r)
		// The redirect carries the query, so it is not stored when the directory or its page is not.
		name := strings.TrimPrefix(cleanPath(r.URL.Path), "/")
		if a.underNoStore(name, a.view.files[name+"/"+indexName]) {
			w.Header().Set("Cache-Control", cacheNoStore)
		}
		// The target is the base path and the name of a directory of the site, so it stays on this host.
		http.Redirect(w, r, target, http.StatusMovedPermanently) //nolint:gosec // Not an open redirect.
		return
	}
	name, ok := a.resolve(r.URL.Path)
	if !ok || a.isStaleCompanion(name) {
		a.notFound(w, r)
		return
	}
	if err := a.serveFile(w, r, name); err != nil {
		// The headers of the file do not apply to the error answer.
		h := w.Header()
		for _, key := range []string{"ETag", headerEncoding, "Vary"} {
			h.Del(key)
		}
		h.Set("Cache-Control", cacheNoStore)
		h.Set("Content-Security-Policy", a.baseCSP)
		if errors.Is(err, fs.ErrNotExist) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		loggerFrom(r.Context()).ErrorContext(r.Context(), "serve file", "file", name, "error", err)
		http.Error(w, "internal server error", http.StatusInternalServerError)
	}
}

// directory returns the address with a trailing slash for a path that names a directory with an
// index.html and has no slash at its end. A page served under the path without the slash would
// resolve its relative links one level too high. The address is built from the name in the view,
// never from the text of the request, and its characters are escaped.
func (a *App) directory(urlPath string) (string, bool) {
	if strings.HasSuffix(urlPath, "/") || strings.ContainsAny(urlPath, "\x00\\") {
		return "", false
	}
	name := strings.TrimPrefix(cleanPath(urlPath), "/")
	if name == "" || !hiddenOK(name, a.wellKnown, false) || !a.view.dirs[name] {
		return "", false
	}
	if _, ok := a.view.files[name+"/"+indexName]; !ok {
		return "", false
	}
	target := url.URL{Path: a.basePath + "/" + name + "/"}
	return target.EscapedPath(), true
}

// redirectQuery returns the query of a request for the target of a redirect, with its question
// mark, or nothing. A query goes into a header, so every byte that is no visible ASCII character
// is written as a percent escape, and so is a number sign, which would start a fragment. The
// query keeps its meaning, and no byte of it can end the header.
func redirectQuery(r *http.Request) string {
	query := r.URL.RawQuery
	if query == "" {
		return ""
	}
	const hex = "0123456789ABCDEF"
	out := make([]byte, 0, len(query)+1)
	out = append(out, '?')
	for _, c := range []byte(query) {
		if c <= ' ' || c >= 0x7f || c == '#' {
			out = append(out, '%', hex[c>>4], hex[c&0x0f])
			continue
		}
		out = append(out, c)
	}
	return string(out)
}

// companions lists the precompressed copies of a file in the order the server prefers them.
var companions = []struct{ coding, suffix string }{{"br", ".br"}, {"zstd", ".zst"}, {"gzip", ".gz"}}

// isStaleCompanion reports whether name is the precompressed copy (.br, .zst or .gz) of a file that
// the settings changed. The copy still holds the placeholders of the build, so it must not be
// served, also not when somebody asks for it by name.
func (a *App) isStaleCompanion(name string) bool {
	for _, c := range companions {
		suffix := c.suffix
		if original, found := strings.CutSuffix(name, suffix); found {
			_, changed := a.overlay.Changed(original)
			return changed
		}
	}
	return false
}

// notFound answers 404. The mode site sends its own 404.html as the body.
func (a *App) notFound(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", cacheNoStore)
	page := a.view.files[notFoundName]
	if doc, found := a.documents[page]; !a.spa && found {
		if body, err := fs.ReadFile(a.fsys, page); err == nil {
			h.Set("Content-Type", contentTypes[".html"])
			h.Set("Content-Security-Policy", doc.CSP)
			h.Set("Content-Length", strconv.Itoa(len(body)))
			w.WriteHeader(http.StatusNotFound)
			if r.Method != http.MethodHead {
				_, _ = w.Write(body)
			}
			return
		}
	}
	http.Error(w, "not found", http.StatusNotFound)
}

func (a *App) serveConfig(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Type", "application/json")
	if a.underNoStore(strings.TrimPrefix(a.configPath, "/")) {
		h.Set("Cache-Control", cacheNoStore)
	} else {
		h.Set("Cache-Control", cacheRevalidate)
	}
	h.Set("ETag", a.configETag)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(a.configBody))
}

// cleanPath returns the path in its normal form with a leading slash.
func cleanPath(urlPath string) string { return path.Clean("/" + urlPath) }

// resolve maps a URL path to the name of the real file to serve, below the root.
// In the mode spa a path that is no file and whose last segment has no dot is a route of
// the app and gets the index. In the mode site such a path is not found, and a
// directory without an index.html is not found either. It reports false for a
// path that must not be served. The page 404.html is served only as the body of a 404.
func (a *App) resolve(urlPath string) (string, bool) {
	if strings.ContainsAny(urlPath, "\x00\\") {
		return "", false
	}
	name := strings.TrimPrefix(cleanPath(urlPath), "/")
	index := a.view.files[indexName]
	if name == "" {
		return index, true
	}
	if !hiddenOK(name, a.wellKnown, false) || name == notFoundName {
		return "", false
	}
	// A path under an immutable prefix (the files of a build with a hash in their name) is never a
	// route of the app: a miss there is a real 404 in every mode.
	fallback := a.spa && name != wellKnownDir && !strings.HasPrefix(name, wellKnownDir+"/") && !a.underImmutable(name)
	switch {
	case a.view.dirs[name]:
		if target, ok := a.view.files[name+"/"+indexName]; ok {
			return target, true
		}
		return index, fallback
	case a.view.files[name] != "":
		return a.view.files[name], true
	case path.Ext(name) == "":
		return index, fallback
	default:
		return "", false
	}
}

// underImmutable reports whether a path is below a prefix of the manifest that holds files with a
// content hash in their name.
func (a *App) underImmutable(name string) bool {
	for _, prefix := range a.immutable {
		if strings.HasPrefix(name+"/", prefix) || strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// underNoStore reports whether any of the names lies below a no_store prefix.
func (a *App) underNoStore(names ...string) bool {
	for _, name := range names {
		for _, prefix := range a.noStore {
			if strings.HasPrefix(name+"/", prefix) || strings.HasPrefix(name, prefix) {
				return true
			}
		}
	}
	return false
}

// cacheControl is long for files below an immutable prefix and revalidates
// everything else.
func (a *App) cacheControl(name string) string {
	for _, p := range a.revalidate {
		if strings.HasPrefix(name, p) {
			return cacheRevalidate
		}
	}
	for _, p := range a.immutable {
		if strings.HasPrefix(name, p) {
			return cacheImmutable
		}
	}
	return cacheRevalidate
}

func (a *App) serveFile(w http.ResponseWriter, r *http.Request, name string) error {
	ext := strings.ToLower(path.Ext(name))
	h := w.Header()
	contentType, ok := contentTypes[ext]
	if !ok {
		contentType = mime.TypeByExtension(ext)
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	h.Set("Content-Type", contentType)
	changed, written := a.overlay.Changed(name)
	if written {
		// The settings changed the content under a name that does not change.
		h.Set("Cache-Control", cacheRevalidate)
	} else {
		h.Set("Cache-Control", a.cacheControl(name))
	}
	// A no_store prefix wins over every other rule. The requested path counts too: in the mode spa
	// a route answers the index.
	if a.underNoStore(strings.TrimPrefix(cleanPath(r.URL.Path), "/"), name) {
		h.Set("Cache-Control", cacheNoStore)
	}
	doc, isDocument := a.documents[name]
	if isDocument {
		h.Set("Content-Security-Policy", doc.CSP)
	}
	if compressible[ext] {
		h.Add("Vary", "Accept-Encoding")
	}

	accept := strings.Join(r.Header.Values("Accept-Encoding"), ",")
	if written && changed.Gzip != nil && compressible[ext] && acceptsCoding(accept, "gzip") {
		// The server compressed the file when it started.
		h.Set(headerEncoding, "gzip")
		h.Set("ETag", `"`+changed.GzipETag+`-gzip"`)
		serveContent(w, r, name, a.lastModified(name, changed.ModTime), bytes.NewReader(changed.Gzip))
		return nil
	}
	for _, enc := range companions {
		// A file that was written again has no valid companion from the build.
		if written || !compressible[ext] || !acceptsCoding(accept, enc.coding) {
			continue
		}
		served, err := a.serveEncoded(w, r, name, name+enc.suffix, enc.coding)
		if err != nil || served {
			return err
		}
	}

	f, err := a.fsys.Open(name)
	if err != nil {
		return fmt.Errorf("open %s: %w", name, err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return fmt.Errorf("stat %s: %w", name, err)
	}
	if !info.Mode().IsRegular() {
		return fs.ErrNotExist
	}
	h.Set("ETag", `"`+a.etags[name]+`"`)
	return serveReader(w, r, name, a.lastModified(name, info.ModTime()), f)
}

// lastModified is the time of a file for Last-Modified, or zero for none. The time of the build
// says nothing about a file that the server changed, and the policy of a document can change
// without its file, so only the content hash validates both.
func (a *App) lastModified(name string, t time.Time) time.Time {
	if _, isDocument := a.documents[name]; isDocument {
		return time.Time{}
	}
	if _, changed := a.overlay.Changed(name); changed {
		return time.Time{}
	}
	return t
}

// serveEncoded serves a file the build compressed ahead of time. It reports
// false when no such file exists.
func (a *App) serveEncoded(w http.ResponseWriter, r *http.Request, name, encodedName, coding string) (bool, error) {
	// The copy is a file that the view may serve, so every rule of the view holds for it too.
	if !a.view.targets[encodedName] {
		return false, nil
	}
	f, err := a.fsys.Open(encodedName)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("open %s: %w", encodedName, err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return false, nil //nolint:nilerr // A broken companion file falls back to the plain file.
	}
	w.Header().Set(headerEncoding, coding)
	w.Header().Set("ETag", `"`+a.etags[encodedName]+"-"+coding+`"`)
	return true, serveReader(w, r, name, a.lastModified(name, info.ModTime()), f)
}

func serveReader(w http.ResponseWriter, r *http.Request, name string, modTime time.Time, f fs.File) error {
	if rs, ok := f.(io.ReadSeeker); ok {
		serveContent(w, r, name, modTime, rs)
		return nil
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return fmt.Errorf("read %s: %w", name, err)
	}
	serveContent(w, r, name, modTime, bytes.NewReader(data))
	return nil
}

// serveContent is http.ServeContent for the content of a file. For an answer with
// Content-Encoding it does two more things. Several ranges get the whole file, because the parts
// of a multipart answer cannot carry the coding of the answer. And the whole file has its
// Content-Length, which sets the time the answer may take.
func serveContent(w http.ResponseWriter, r *http.Request, name string, modTime time.Time, content io.ReadSeeker) {
	if w.Header().Get(headerEncoding) != "" {
		if strings.Contains(r.Header.Get("Range"), ",") {
			r = r.Clone(r.Context())
			r.Header.Del("Range")
		}
		// A size that cannot be found is left to ServeContent, which seeks the same way.
		size, err := content.Seek(0, io.SeekEnd)
		if _, back := content.Seek(0, io.SeekStart); err == nil && back == nil {
			w = &lengthWriter{ResponseWriter: w, size: size}
		}
	}
	http.ServeContent(w, r, name, modTime, content)
}

// lengthWriter sets Content-Length on an answer with the whole file, which ServeContent leaves
// out when Content-Encoding is set. It waits for the status: an answer without a body, such as a
// 412, must not have the length of the file.
type lengthWriter struct {
	http.ResponseWriter
	size int64
}

func (l *lengthWriter) WriteHeader(status int) {
	if status == http.StatusOK && l.Header().Get("Content-Length") == "" {
		l.Header().Set("Content-Length", strconv.FormatInt(l.size, 10))
	}
	l.ResponseWriter.WriteHeader(status)
}

// Unwrap lets http.ResponseController reach the real writer.
func (l *lengthWriter) Unwrap() http.ResponseWriter { return l.ResponseWriter }

// acceptsCoding reports whether an Accept-Encoding header allows a coding.
func acceptsCoding(header, coding string) bool {
	wildcard := false
	for part := range strings.SplitSeq(header, ",") {
		token, params, _ := strings.Cut(strings.TrimSpace(part), ";")
		token = strings.TrimSpace(token)
		if token != "*" && !strings.EqualFold(token, coding) {
			continue
		}
		params = strings.ReplaceAll(strings.ToLower(params), " ", "")
		params = strings.TrimLeft(params, "\t")
		allowed := true
		if q, found := strings.CutPrefix(params, "q="); found {
			if v, err := strconv.ParseFloat(q, 64); err == nil && v <= 0 {
				allowed = false
			}
		}
		if token != "*" {
			return allowed
		}
		wildcard = allowed
	}
	return wildcard
}
