// SPDX-License-Identifier: Apache-2.0

package serve_test

import (
	"bytes"
	"compress/gzip"
	"testing"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
)

// pack compresses a text the way a build writes a precompressed copy: "br", "zstd" or "gzip".
func pack(t testing.TB, coding, plain string) []byte {
	t.Helper()
	var out bytes.Buffer
	var err error
	switch coding {
	case "br":
		w := brotli.NewWriter(&out)
		_, _ = w.Write([]byte(plain))
		err = w.Close()
	case "zstd":
		var w *zstd.Encoder
		if w, err = zstd.NewWriter(&out); err == nil {
			_, _ = w.Write([]byte(plain))
			err = w.Close()
		}
	default:
		w := gzip.NewWriter(&out)
		_, _ = w.Write([]byte(plain))
		err = w.Close()
	}
	if err != nil {
		t.Fatalf("compress with %s: %v", coding, err)
	}
	return out.Bytes()
}
