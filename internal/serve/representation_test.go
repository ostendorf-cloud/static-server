// SPDX-License-Identifier: Apache-2.0

package serve_test

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/ostendorf-cloud/static-server/internal/token"
)

var buildTime = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func gzipped() map[string]string { return map[string]string{"Accept-Encoding": "gzip"} }

// gzipAt is a gzip copy of a text, written with a level.
func gzipAt(t testing.TB, level int, plain string) []byte {
	t.Helper()
	var out bytes.Buffer
	w, err := gzip.NewWriterLevel(&out, level)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte(plain))
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// Two builds with the same content and other bytes in their copies must not share a tag: a client
// would join a range of one stream to the start of the other.
func TestACompressedTagBelongsToItsBytes(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"app.js", "page.html"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			const plain = "the same content in both builds"
			packed := [2][]byte{gzipAt(t, gzip.BestCompression-1, plain), gzipAt(t, gzip.BestCompression, plain)}
			if len(packed[0]) != len(packed[1]) || bytes.Equal(packed[0], packed[1]) {
				t.Fatalf("the copies must have one size and other bytes: %d and %d", len(packed[0]), len(packed[1]))
			}
			var sites [2]http.Handler
			for i := range sites {
				sites[i] = build(t, fstest.MapFS{
					"index.html": {Data: []byte("<p>x</p>"), ModTime: buildTime},
					name:         {Data: []byte(plain), ModTime: buildTime},
					name + ".gz": {Data: packed[i], ModTime: buildTime},
				}, "", nil)
			}
			first := do(t, sites[0], http.MethodGet, "/"+name, gzipped()).Header().Get("ETag")
			second := do(t, sites[1], http.MethodGet, "/"+name, gzipped()).Header().Get("ETag")
			if first == "" || first == second {
				t.Errorf("ETags of other bytes: %q and %q", first, second)
			}
			r := do(t, sites[1], http.MethodGet, "/"+name, map[string]string{"Accept-Encoding": "gzip", "Range": "bytes=4-", "If-Range": first})
			if r.Code != http.StatusOK || r.body != string(packed[1]) {
				t.Errorf("If-Range with the tag of the other build = %d with %d bytes, want 200 with the whole file", r.Code, len(r.body))
			}
		})
	}
}

func TestATagBelongsToTheBytesNotToTimeAndSize(t *testing.T) {
	t.Parallel()
	var tags [2]string
	for i, content := range []string{"first", "other"} {
		h := build(t, fstest.MapFS{
			"index.html": {Data: []byte("<p>x</p>")},
			"data.bin":   {Data: []byte(content), ModTime: buildTime},
		}, "", nil)
		tags[i] = get(t, h, "/data.bin").Header().Get("ETag")
	}
	if tags[0] == "" || tags[0] == tags[1] {
		t.Errorf("ETags of other bytes: %q and %q", tags[0], tags[1])
	}
}

// rewritten is a site with a script that the settings change and a file that they do not.
func rewritten(t testing.TB) http.Handler {
	t.Helper()
	return build(t, fstest.MapFS{
		"index.html": {Data: []byte("<p>x</p>"), ModTime: buildTime},
		"app.js":     {Data: []byte(strings.Repeat("var u='"+token.Value("origin")+"';\n", 60)), ModTime: buildTime},
		"plain.js":   {Data: []byte("1"), ModTime: buildTime},
	}, "", map[string]string{"PUBLIC_URL": "https://example.com"})
}

func TestTheGzipTagOfARewrittenFileIsItsHash(t *testing.T) {
	t.Parallel()
	r := do(t, rewritten(t), http.MethodGet, "/app.js", gzipped())
	sum := sha256.Sum256([]byte(r.body))
	if want := `"` + hex.EncodeToString(sum[:12]) + `-gzip"`; r.Header().Get("ETag") != want {
		t.Errorf("ETag = %q, want %q", r.Header().Get("ETag"), want)
	}
}

// The time of the build says nothing about content that the settings wrote.
func TestARewrittenFileHasNoLastModified(t *testing.T) {
	t.Parallel()
	h := rewritten(t)
	since := buildTime.Add(time.Hour).Format(http.TimeFormat)
	for _, accept := range []string{"", "gzip"} {
		r := do(t, h, http.MethodGet, "/app.js", map[string]string{"Accept-Encoding": accept, "If-Modified-Since": since})
		if r.Code != http.StatusOK || r.Header().Get("Last-Modified") != "" {
			t.Errorf("Accept-Encoding %q: %d, Last-Modified %q, want 200 without one", accept, r.Code, r.Header().Get("Last-Modified"))
		}
	}
	if got := get(t, h, "/plain.js").Header().Get("Last-Modified"); got != buildTime.Format(http.TimeFormat) {
		t.Errorf("Last-Modified of an unchanged file = %q", got)
	}
}

func TestSeveralRangesOfACompressedAnswerGetTheWholeFile(t *testing.T) {
	t.Parallel()
	const plain = "0123456789"
	h := build(t, fstest.MapFS{
		"index.html": {Data: []byte("<p>x</p>")},
		"app.js":     {Data: []byte(plain)},
		"app.js.gz":  {Data: pack(t, "gzip", plain)},
		"changed.js": {Data: []byte(strings.Repeat("var u='"+token.Value("origin")+"';\n", 60))},
	}, "", map[string]string{"PUBLIC_URL": "https://example.com"})
	for _, target := range []string{"/app.js", "/changed.js"} {
		whole := do(t, h, http.MethodGet, target, gzipped())
		if whole.Header().Get("Content-Encoding") != "gzip" {
			t.Fatalf("GET %s is not compressed", target)
		}
		r := do(t, h, http.MethodGet, target, map[string]string{"Accept-Encoding": "gzip", "Range": "bytes=0-1,5-6"})
		if r.Code != http.StatusOK || r.body != whole.body || strings.HasPrefix(r.Header().Get("Content-Type"), "multipart/") {
			t.Errorf("GET %s with two ranges = %d %q, %d bytes, want 200 with the whole encoded file", target, r.Code, r.Header().Get("Content-Type"), len(r.body))
		}
		one := do(t, h, http.MethodGet, target, map[string]string{"Accept-Encoding": "gzip", "Range": "bytes=0-1"})
		if one.Code != http.StatusPartialContent || one.body != whole.body[:2] {
			t.Errorf("GET %s with one range = %d with %d bytes, want 206", target, one.Code, len(one.body))
		}
	}
	r := do(t, h, http.MethodGet, "/app.js", map[string]string{"Range": "bytes=0-1,5-6"})
	if r.Code != http.StatusPartialContent || !strings.HasPrefix(r.Header().Get("Content-Type"), "multipart/byteranges") {
		t.Errorf("two ranges without encoding = %d %q, want 206 multipart", r.Code, r.Header().Get("Content-Type"))
	}
}

// deadlines records the write deadline that the handler sets.
type deadlines struct {
	*httptest.ResponseRecorder
	deadline time.Time
}

func (d *deadlines) SetWriteDeadline(t time.Time) error {
	d.deadline = t
	return nil
}

// noise is text that hardly compresses, the same in every run.
func noise(n int) []byte {
	data := make([]byte, n)
	_, _ = rand.NewChaCha8([32]byte{}).Read(data)
	return data
}

func TestALargeCompressedAnswerHasItsLengthAndTheTimeForIt(t *testing.T) {
	t.Parallel()
	plain := string(noise(13 << 10))
	h := build(t, fstest.MapFS{
		"index.html": {Data: []byte("<p>x</p>")},
		"app.js":     {Data: []byte(plain)},
		"app.js.gz":  {Data: pack(t, "gzip", plain)},
		"changed.js": {Data: []byte("var u='" + token.Value("origin") + "',n='" + hex.EncodeToString(noise(16<<10)) + "';")},
	}, "limits: {min_rate: 1, response_timeout_floor: 5}\n", map[string]string{"PUBLIC_URL": "https://example.com"})

	ask := func(target string, headers map[string]string) (*deadlines, time.Duration) {
		w := &deadlines{ResponseRecorder: httptest.NewRecorder()}
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, nil)
		req.Header.Set("Accept-Encoding", "gzip")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		start := time.Now()
		h.ServeHTTP(w, req)
		return w, w.deadline.Sub(start)
	}
	for _, target := range []string{"/app.js", "/changed.js"} {
		w, allowed := ask(target, nil)
		size := w.Body.Len()
		if w.Header().Get("Content-Encoding") != "gzip" || size < 8<<10 {
			t.Fatalf("GET %s: encoding %q, %d bytes", target, w.Header().Get("Content-Encoding"), size)
		}
		if got := w.Header().Get("Content-Length"); got != strconv.Itoa(size) {
			t.Errorf("GET %s: Content-Length = %q, want %d", target, got, size)
		}
		if want := time.Duration(size) * time.Second / 1024; allowed < want-time.Second || allowed > want+time.Second {
			t.Errorf("GET %s: %d bytes get %v, want about %v", target, size, allowed, want)
		}
		for status, headers := range map[int]map[string]string{
			http.StatusPreconditionFailed: {"If-Match": `"other"`},
			http.StatusNotModified:        {"If-None-Match": w.Header().Get("ETag")},
		} {
			r, _ := ask(target, headers)
			if r.Code != status || r.Header().Get("Content-Length") != "" {
				t.Errorf("GET %s = %d, Content-Length %q, want %d without one", target, r.Code, r.Header().Get("Content-Length"), status)
			}
		}
	}
}

func TestHeadIgnoresRange(t *testing.T) {
	t.Parallel()
	const css = "body { color: red }"
	h := build(t, fstest.MapFS{
		"index.html": {Data: []byte("<p>home</p>")},
		"app.css":    {Data: []byte(css), ModTime: buildTime},
		"app.css.gz": {Data: pack(t, "gzip", css), ModTime: buildTime},
	}, "variables: {title: {type: text, default: Home}}\nruntime_config: {path: /config.json, variables: [title]}", map[string]string{"PUBLIC_URL": "https://example.com/app"})
	for _, tc := range []struct{ target, accept string }{
		{"/app/app.css", "identity"}, {"/app/app.css", "gzip"}, {"/app/config.json", "identity"},
	} {
		headers := map[string]string{"Accept-Encoding": tc.accept}
		whole := do(t, h, http.MethodGet, tc.target, headers)
		head := do(t, h, http.MethodHead, tc.target, headers)
		if whole.Code != http.StatusOK || head.Code != http.StatusOK || head.Header().Get("Content-Length") != strconv.Itoa(len(whole.body)) || head.Header().Get("ETag") == "" {
			t.Fatalf("%v: GET %d, HEAD %d %v", tc, whole.Code, head.Code, head.Header())
		}
		for _, span := range []string{"bytes=0-2", "bytes=999999-"} {
			headers["Range"] = span
			r := do(t, h, http.MethodHead, tc.target, headers)
			if r.Code != http.StatusOK || r.body != "" || r.Header().Get("Content-Range") != "" {
				t.Errorf("HEAD %v %s = %d with %d bytes", tc, span, r.Code, len(r.body))
			}
			for _, key := range []string{"Content-Length", "Content-Encoding", "ETag", "Last-Modified"} {
				if r.Header().Get(key) != head.Header().Get(key) {
					t.Errorf("HEAD %v %s changed %s", tc, span, key)
				}
			}
			got := do(t, h, http.MethodGet, tc.target, headers)
			if span == "bytes=0-2" {
				if got.Code != http.StatusPartialContent || got.body != whole.body[:3] {
					t.Errorf("GET %v %s = %d, want first three bytes", tc, span, got.Code)
				}
			} else if got.Code != http.StatusRequestedRangeNotSatisfiable {
				t.Errorf("GET %v %s = %d, want 416", tc, span, got.Code)
			}
		}
		headers["If-None-Match"] = head.Header().Get("ETag")
		if r := do(t, h, http.MethodHead, tc.target, headers); r.Code != http.StatusNotModified || r.body != "" {
			t.Errorf("conditional HEAD %v = %d, want 304", tc, r.Code)
		}
	}
}

func TestWildcardOnRewrittenHTML(t *testing.T) {
	t.Parallel()
	page := strings.Repeat("<a href=\""+token.Value("origin")+"/x\">x</a>\n", 60)
	h := build(t, fstest.MapFS{"index.html": {Data: []byte(page)}}, "", map[string]string{"PUBLIC_URL": "https://example.com"})
	checkWildcard(t, h, "/", do(t, h, http.MethodGet, "/", gzipped()).body)
}

func checkWildcard(t *testing.T, h http.Handler, target, packed string) {
	t.Helper()
	for _, accept := range []string{"identity;q=0, *", "*;q=0, gzip"} {
		r := do(t, h, http.MethodGet, target, map[string]string{"Accept-Encoding": accept})
		checkGzip(t, r, packed, accept)
	}
	for _, accept := range []string{
		"*, gzip;q=0", "gzip;q=0, *",
		"identity, *; q=0", "identity, *;\tq=0",
		"*, gzip; q=0", "*, gzip;\tq=0",
	} {
		r := do(t, h, http.MethodGet, target, map[string]string{"Accept-Encoding": accept})
		if r.Header().Get("Content-Encoding") != "" || r.body != get(t, h, target).body {
			t.Errorf("%s with %q: want identity", target, accept)
		}
	}
}

func checkGzip(t *testing.T, r response, packed, accept string) {
	t.Helper()
	sum := sha256.Sum256([]byte(packed))
	tag := `"` + hex.EncodeToString(sum[:12]) + `-gzip"`
	if r.Code != http.StatusOK || r.body != packed || r.Header().Get("Content-Encoding") != "gzip" ||
		r.Header().Get("Content-Length") != strconv.Itoa(len(packed)) || r.Header().Get("ETag") != tag ||
		r.Header().Get("Vary") != "Accept-Encoding" {
		t.Errorf("%q: got %d, %d bytes, encoding %q, length %q, tag %q, vary %q, want %d gzip bytes with tag %s",
			accept, r.Code, len(r.body), r.Header().Get("Content-Encoding"), r.Header().Get("Content-Length"),
			r.Header().Get("ETag"), r.Header().Get("Vary"), len(packed), tag)
	}
}
