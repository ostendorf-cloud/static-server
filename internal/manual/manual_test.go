// SPDX-License-Identifier: Apache-2.0

package manual_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ostendorf-cloud/static-server/internal/flags"
	"github.com/ostendorf-cloud/static-server/internal/manual"
)

var commands = []string{"serve", "check", "healthcheck", "version", "help", "man", "completion", "service"}

func TestTheManPageNamesEveryCommandAndFlag(t *testing.T) {
	t.Parallel()
	page := manual.Man("1.2.3")
	if !strings.HasPrefix(page, `.TH STATIC\-SERVER 1 "" "static\-server 1.2.3"`) {
		t.Errorf("the page starts with %.80q", page)
	}
	for _, section := range []string{".SH NAME", ".SH SYNOPSIS", ".SH COMMANDS", ".SH OPTIONS", ".SH EXIT STATUS"} {
		if !strings.Contains(page, section+"\n") {
			t.Errorf("the page has no %s", section)
		}
	}
	for _, command := range commands {
		if !strings.Contains(page, ".B "+command) {
			t.Errorf("the page does not name the command %s", command)
		}
	}
	for _, f := range flags.Mirrors() {
		name := `\-\-` + strings.ReplaceAll(f.Name, "-", `\-`)
		if !strings.Contains(page, ".B "+name) || !strings.Contains(page, "STATIC_SERVER_"+f.Variable) {
			t.Errorf("the page does not name --%s with its variable", f.Name)
		}
	}
	for _, name := range []string{`\-\-var`, `\-\-deny\-source\-maps`} {
		if !strings.Contains(page, ".B "+name) {
			t.Errorf("the page does not name %s", name)
		}
	}
}

// TestAVersionCannotWriteARequest gives the page a version that tries to start a request of its
// own. The version comes from the linker, and the page must stay one page whatever it holds.
func TestAVersionCannotWriteARequest(t *testing.T) {
	t.Parallel()
	for _, version := range []string{"1.0\n.so /etc/passwd", `1.0" "x`, `\fBbold`, ".so x", "'so x", "1.0\r\n.pso id"} {
		page := manual.Man(version)
		first, _, _ := strings.Cut(page, "\n")
		if !strings.HasPrefix(first, ".TH ") || strings.Count(first, `"`) != 6 {
			t.Errorf("version %q: the title line is %q", version, first)
		}
		for line := range strings.SplitSeq(page, "\n") {
			if strings.HasPrefix(line, ".so") || strings.HasPrefix(line, ".pso") || strings.HasPrefix(line, "'so") {
				t.Errorf("version %q wrote the request %q", version, line)
			}
		}
		if strings.Contains(page, `\fBbold`) {
			t.Errorf("version %q wrote an escape", version)
		}
	}
}

func TestEveryCompletionNamesEveryCommandAndFlag(t *testing.T) {
	t.Parallel()
	for _, shell := range manual.Shells() {
		script, err := manual.Completion(shell)
		if err != nil {
			t.Fatalf("%s: %v", shell, err)
		}
		for _, command := range commands {
			if !strings.Contains(script, command) {
				t.Errorf("%s: the completion does not name the command %s", shell, command)
			}
		}
		for _, f := range flags.Mirrors() {
			if !strings.Contains(script, f.Name) {
				t.Errorf("%s: the completion does not name --%s", shell, f.Name)
			}
		}
		for _, name := range []string{"var", "deny-source-maps"} {
			if !strings.Contains(script, name) {
				t.Errorf("%s: the completion does not name --%s", shell, name)
			}
		}
	}
}

func TestNoCompletionForAnotherShell(t *testing.T) {
	t.Parallel()
	for _, shell := range []string{"", "sh", "BASH", "bash ", "powershell", "bash;id", "../bash", "bash\x00"} {
		if script, err := manual.Completion(shell); err == nil || script != "" {
			t.Errorf("Completion(%q) = %q, %v", shell, script, err)
		}
	}
}

// TestTheShellsAcceptTheirCompletion lets each shell that this machine has read its script
// without running it. A shell that is not installed is not tested here: the structure tests
// above run everywhere.
func TestTheShellsAcceptTheirCompletion(t *testing.T) {
	t.Parallel()
	for _, shell := range manual.Shells() {
		path, err := exec.LookPath(shell)
		if err != nil {
			t.Logf("%s is not installed", shell)
			continue
		}
		script, err := manual.Completion(shell)
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(t.TempDir(), "completion")
		if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
			t.Fatal(err)
		}
		args := []string{"-n", file}
		if shell == manual.Fish {
			args = []string{"--no-execute", file}
		}
		if out, err := exec.CommandContext(t.Context(), path, args...).CombinedOutput(); err != nil { //nolint:gosec // A shell of this machine reads a file of this test.
			t.Errorf("%s refuses its completion: %v\n%s", shell, err, out)
		}
	}
}
