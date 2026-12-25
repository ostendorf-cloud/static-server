// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// missingFiles returns the paths that the warnings of check name, sorted.
func missingFiles(t *testing.T, log string) []string {
	t.Helper()
	var paths []string
	for _, line := range strings.Split(strings.TrimSpace(log), "\n") {
		var entry struct{ Level, Msg, Path string }
		if json.Unmarshal([]byte(line), &entry) == nil && entry.Level == "WARN" &&
			strings.Contains(entry.Msg, "the server will not start without it") {
			paths = append(paths, entry.Path)
		}
	}
	slices.Sort(paths)
	return paths
}

func TestCheckLoadsTheFilesOfTLS(t *testing.T) {
	t.Parallel()
	type files struct {
		cert, key string
		// code is the exit code of check, and missing the files its warnings name.
		code    int
		missing []string
	}
	for name, place := range map[string]func(t *testing.T, dir string) files{
		"a good pair": func(t *testing.T, dir string) files {
			cert, key := certificate(t, dir)
			return files{cert: cert, key: key}
		},
		"no paths": func(*testing.T, string) files { return files{} },
		"no files": func(_ *testing.T, dir string) files {
			cert, key := filepath.Join(dir, "tls.crt"), filepath.Join(dir, "tls.key")
			return files{cert: cert, key: key, missing: []string{cert, key}}
		},
		"no certificate": func(t *testing.T, dir string) files {
			_, key := certificate(t, dir)
			cert := filepath.Join(dir, "other.crt")
			return files{cert: cert, key: key, missing: []string{cert}}
		},
		"no key": func(t *testing.T, dir string) files {
			cert, _ := certificate(t, dir)
			key := filepath.Join(dir, "other.key")
			return files{cert: cert, key: key, missing: []string{key}}
		},
		"the key of another certificate": func(t *testing.T, dir string) files {
			cert, _ := certificate(t, dir)
			_, key := certificate(t, filepath.Join(dir, "other"))
			return files{cert: cert, key: key, code: 1}
		},
		"a certificate that is none": func(t *testing.T, dir string) files {
			cert, key := certificate(t, dir)
			if err := os.WriteFile(cert, []byte("no certificate"), 0o600); err != nil {
				t.Fatal(err)
			}
			return files{cert: cert, key: key, code: 1}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			l := newLayout(t)
			want := place(t, filepath.Join(l.parent, "tls"))
			code, out, errOut := run(t.Context(), t, l.environ(want.cert, want.key), "check")
			if code != want.code {
				t.Fatalf("check = %d %q %q, want %d", code, out, errOut, want.code)
			}
			if want.code == 0 && !strings.HasPrefix(out, "ok:") {
				t.Errorf("check printed %q, want ok", out)
			}
			if want.code == 1 && !strings.Contains(errOut, "prepare TLS") {
				t.Errorf("check logged %q, want prepare TLS", errOut)
			}
			if diff := cmp.Diff(want.missing, missingFiles(t, errOut)); diff != "" {
				t.Errorf("missing files (-want +got):\n%s\n%s", diff, errOut)
			}
		})
	}
}
