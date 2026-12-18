// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"strings"
	"testing"
)

func TestManAndCompletion(t *testing.T) {
	t.Parallel()
	if code, out, _ := run(t.Context(), t, nil, "man"); code != 0 || !strings.HasPrefix(out, ".TH STATIC") || !strings.Contains(out, "1.2.3") {
		t.Errorf("man = %d %.60q", code, out)
	}
	for _, shell := range []string{"bash", "zsh", "fish"} {
		if code, out, _ := run(t.Context(), t, nil, "completion", shell); code != 0 || !strings.Contains(out, "static-server") {
			t.Errorf("completion %s = %d %.60q", shell, code, out)
		}
	}
	for _, args := range [][]string{
		{"man", "page"},
		{"completion"},
		{"completion", "powershell"},
		{"completion", "bash", "zsh"},
		{"completion", "--help"},
		{"completion", "bash;id"},
		{"completion", ""},
	} {
		if code, out, errOut := run(t.Context(), t, nil, args...); code != 2 || out != "" || !strings.Contains(errOut, "usage") {
			t.Errorf("%v = %d %q %q, want 2 and the usage", args, code, out, errOut)
		}
	}
}
