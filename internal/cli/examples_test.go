// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestTheExamplesPassTheCheck runs `check` on the sites the examples ship, so a change of the server
// that breaks an example is found without a container.
func TestTheExamplesPassTheCheck(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]string{
		"site": "ok: mode site, 3 HTML documents,",
		"spa":  "ok: mode spa, 1 HTML documents,",
	} {
		dir := filepath.Join("..", "..", "build", "examples", name)
		environ := []string{"STATIC_SERVER_DIR=" + filepath.Join(dir, "public"), "STATIC_SERVER_MANIFEST=" + filepath.Join(dir, "static-server.yaml")}
		if code, out, errOut := run(t.Context(), t, environ, "check"); code != 0 || !strings.Contains(out, want) {
			t.Errorf("example %s: check = %d %q %q, want %q", name, code, out, errOut, want)
		}
	}
}
