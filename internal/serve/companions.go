// SPDX-License-Identifier: Apache-2.0

package serve

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/zstd"
)

// zstdWindowFloor is the window that the decoder of Zstandard grants a copy of a small file. The
// levels of the format without its long mode use windows up to 8 MiB, also for a small file that
// was compressed as a stream.
const zstdWindowFloor = 8 << 20

// decoder opens the reader that decodes a precompressed copy of a coding. plainSize is the size
// of the file that the copy must decode to.
//
// A compressed stream names the window that its decoder has to keep, and a few bytes can name a
// huge one. So the memory of the decoder has a bound of its own, apart from the bound of the
// decoded bytes: the Zstandard decoder refuses a window larger than the file needs, with a small
// floor. A copy that was made with a larger window than its file has bytes is refused with it. The
// Brotli decoder keeps at most the 16 MiB of the format, because this server never turns on the
// large window of Brotli, and gzip keeps 32 KiB.
func decoder(coding string, r io.Reader, plainSize int) (io.Reader, func(), error) {
	switch coding {
	case "br":
		return brotli.NewReader(r), func() {}, nil
	case "zstd":
		window := uint64(max(plainSize, zstdWindowFloor))
		d, err := zstd.NewReader(r, zstd.WithDecoderConcurrency(1), zstd.WithDecoderMaxWindow(window), zstd.WithDecoderMaxMemory(window))
		if err != nil {
			return nil, nil, fmt.Errorf("open the decoder: %w", err)
		}
		return d, d.Close, nil
	default:
		d, err := gzip.NewReader(r)
		if err != nil {
			return nil, nil, fmt.Errorf("open the decoder: %w", err)
		}
		return d, func() { _ = d.Close() }, nil
	}
}

// verifyCompanions decodes every precompressed copy that the server may serve and compares it
// with its plain file. The server checks the plain file: its placeholders, its inline code and
// its policy. A copy that holds other bytes would go out under the policy and the validator of
// a file that it is not, so such a site does not start, as a site with a left placeholder does
// not. The check of an image build finds it the same way.
//
// A copy never decodes to more than its plain file holds: the read stops one byte after that
// size, so a small copy cannot make the server fill its memory.
func (a *App) verifyCompanions() error {
	names := make([]string, 0, len(a.view.targets))
	for name := range a.view.targets {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if !compressible[strings.ToLower(path.Ext(name))] {
			continue
		}
		// A file that the settings changed has no copy that is served.
		if _, changed := a.overlay.Changed(name); changed {
			continue
		}
		var plain []byte
		for _, companion := range companions {
			copyName := name + companion.suffix
			if !a.view.targets[copyName] {
				continue
			}
			if plain == nil {
				var err error
				if plain, err = fs.ReadFile(a.fsys, name); err != nil {
					return fmt.Errorf("read %s: %w", name, err)
				}
			}
			if err := sameContent(a.fsys, copyName, companion.coding, plain); err != nil {
				return fmt.Errorf("the precompressed copy %s is not its file %s (%w): build the copies again or remove this one", copyName, name, err)
			}
		}
	}
	return nil
}

// sameContent reports an error unless the copy decodes to exactly the bytes of plain.
func sameContent(fsys fs.FS, copyName, coding string, plain []byte) error {
	packed, err := fs.ReadFile(fsys, copyName)
	if err != nil {
		return fmt.Errorf("read the copy: %w", err)
	}
	reader, closeDecoder, err := decoder(coding, bytes.NewReader(packed), len(plain))
	if err != nil {
		return err
	}
	defer closeDecoder()
	decoded, err := io.ReadAll(io.LimitReader(reader, int64(len(plain))+1))
	if err != nil {
		return fmt.Errorf("it does not decode as %s: %w", coding, err)
	}
	if !bytes.Equal(decoded, plain) {
		return fmt.Errorf("it decodes to other bytes than the file holds")
	}
	return nil
}
