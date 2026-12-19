// SPDX-License-Identifier: Apache-2.0

package staticserver_test

import (
	"os"
	"strings"
	"testing"
)

// TestTheBinaryHasFewDependencies keeps the supply chain of the server short: a library for the
// metrics format would bring protobuf and procfs, and the manifest and the HTML need two modules.
// The third, golang.org/x/sys, speaks to the service control manager of Windows. Two more decode
// Brotli and Zstandard, which the standard library cannot, so the server can check at start that
// a precompressed copy holds the bytes of its file.
func TestTheBinaryHasFewDependencies(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, banned := range []string{"prometheus", "protobuf", "procfs"} {
		if strings.Contains(text, banned) {
			t.Errorf("go.mod names %s", banned)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "go.yaml.in/yaml/v3") || strings.Contains(line, "golang.org/x/net") || strings.Contains(line, "golang.org/x/sys") {
			if strings.Contains(line, "// indirect") {
				t.Errorf("a direct dependency is marked indirect: %s", line)
			}
		}
	}
}
