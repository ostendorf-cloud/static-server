// SPDX-License-Identifier: Apache-2.0

package memfs

import (
	"bytes"
	"testing"
	"testing/fstest"
)

// A copy with a bound reserves the room of a file once. A buffer that is too small for the last
// read grows to twice the size of the file.
func TestACopyWithABoundReservesNoSecondFile(t *testing.T) {
	t.Parallel()
	const size = 1 << 20
	files, err := Copy(fstest.MapFS{"big.bin": {Data: make([]byte, size)}}, 2*size, nil)
	if err != nil {
		t.Fatal(err)
	}
	data := files.nodes["big.bin"].data
	if len(data) != size || cap(data) > size+16*bytes.MinRead {
		t.Errorf("len %d, cap %d, want %d and at most %d", len(data), cap(data), size, size+16*bytes.MinRead)
	}
}
