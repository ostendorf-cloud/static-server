// SPDX-License-Identifier: Apache-2.0

package serve_test

import (
	"bytes"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/klauspost/compress/zstd"
)

// largeWindow is a Zstandard frame of a few bytes that tells its decoder to keep a window of
// 128 MiB: the magic number, a frame header without a content size, the window descriptor for
// 2^27 bytes, and one raw block that holds the text and ends the frame.
func largeWindow(text string) []byte {
	frame := []byte{0x28, 0xb5, 0x2f, 0xfd, 0x00, 17 << 3}
	// The header of a raw block, the last one: three bytes with the size of a short text.
	header := len(text)<<3 | 1
	frame = append(frame, byte(header&0xff), byte(header>>8&0xff), byte(header>>16&0xff)) //nolint:gosec // Each value is one byte.
	return append(frame, text...)
}

// TestACopyCannotMakeTheDecoderKeepAHugeWindow gives a small file a copy that names a window of
// 128 MiB. The server refuses the copy and does not set that memory aside for it. The test does
// not run in parallel, because it measures what the process allocates.
func TestACopyCannotMakeTheDecoderKeepAHugeWindow(t *testing.T) {
	const page = "<!doctype html><title>home</title><p>home</p>"
	copyOf := largeWindow(page)
	// The frame is a valid one: a decoder without a bound decodes it to the page.
	free, err := zstd.NewReader(bytes.NewReader(copyOf), zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxWindow(1<<30))
	if err != nil {
		t.Fatal(err)
	}
	var decoded bytes.Buffer
	if _, err := decoded.ReadFrom(free); err != nil || decoded.String() != page {
		t.Fatalf("the frame of this test is not a valid one: %q, %v", decoded.String(), err)
	}
	free.Close()

	files := fstest.MapFS{"index.html": {Data: []byte(page)}, "index.html.zst": {Data: copyOf}}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	err = newApp(t, files, nil)
	runtime.ReadMemStats(&after)
	if err == nil || !strings.Contains(err.Error(), "the precompressed copy index.html.zst") {
		t.Fatalf("NewApp = %v, want a refusal of the copy", err)
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 32<<20 {
		t.Errorf("the start allocated %d MiB for a copy of %d bytes", grew>>20, len(copyOf))
	}
}

// TestACopyWithAnOrdinaryWindowStarts keeps the bound from refusing what tools write: a small
// file compressed as a stream, which names a window larger than the file.
func TestACopyWithAnOrdinaryWindowStarts(t *testing.T) {
	t.Parallel()
	const page = "<!doctype html><title>home</title><p>home</p>"
	var packed bytes.Buffer
	w, err := zstd.NewWriter(&packed, zstd.WithWindowSize(8<<20), zstd.WithSingleSegment(false))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write([]byte(page)); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{"index.html": {Data: []byte(page)}, "index.html.zst": {Data: packed.Bytes()}}
	if err := newApp(t, files, nil); err != nil {
		t.Errorf("NewApp with a copy that names a window of 8 MiB: %v", err)
	}
}
