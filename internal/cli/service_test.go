// SPDX-License-Identifier: Apache-2.0

package cli_test

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestServiceRefusesACommandLineThatCannotStart covers what `service install` checks before it
// asks the system for anything, so it runs on every system.
func TestServiceRefusesACommandLineThatCannotStart(t *testing.T) {
	t.Parallel()
	dir := folder(t, map[string]string{"index.html": "<p>home</p>"})
	empty := t.TempDir()
	for name, tt := range map[string]struct {
		args []string
		want string
	}{
		"no command":                    {nil, "usage"},
		"a command that is none":        {[]string{"start"}, "usage"},
		"uninstall with an argument":    {[]string{"uninstall", "now"}, "usage"},
		"install without directory":     {[]string{"install"}, "absolute path"},
		"a relative directory":          {[]string{"install", "site"}, "absolute path"},
		"a relative manifest":           {[]string{"install", "--manifest", "m.yaml", dir}, "manifest must be an absolute path"},
		"a relative certificate":        {[]string{"install", "--tls-cert", "tls.crt", "--tls-key", filepath.Join(dir, "k"), dir}, "tls cert file must be an absolute path"},
		"an unknown flag":               {[]string{"install", "--user", "SYSTEM", dir}, "not defined"},
		"a flag given twice":            {[]string{"install", "--listen", ":1", "--listen", ":2", dir}, "given twice"},
		"two directories":               {[]string{"install", dir, dir}, "one directory"},
		"watch mode":                    {[]string{"install", "--watch", dir}, "neither --watch"},
		"socket activation":             {[]string{"install", "--socket-activation", dir}, "neither --watch"},
		"a listen address that is none": {[]string{"install", "--listen", "nope", dir}, "LISTEN_ADDR"},
		"a directory without a site":    {[]string{"install", filepath.Join(empty, "nothing")}, "not a directory"},
		"a value of the manifest":       {[]string{"install", "--var", "api_url=https://api.example.com", dir}, "takes no --var"},
		"a value after the directory":   {[]string{"install", dir, "--var=owner=x"}, "takes no --var"},
		"the path switch alone":         {[]string{"install", "--allow-any-path"}, "absolute path"},
		// The switch is taken out first, so the flag before it takes the directory as its value.
		"the path switch as a value": {[]string{"install", "--listen", "--allow-any-path", dir}, "absolute path"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			code, out, errOut := run(t.Context(), t, nil, append([]string{"service"}, tt.args...)...)
			if code != 2 || out != "" || !strings.Contains(errOut, tt.want) {
				t.Errorf("service %v = %d %q %q, want 2 with %q", tt.args, code, out, errOut, tt.want)
			}
		})
	}
}

// TestServiceNeedsWindows runs the commands that reach the system on a system without Windows
// services. The test for Windows itself is the smoke test, which installs and starts the service.
func TestServiceNeedsWindows(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("on Windows the smoke test installs, starts and removes the service")
	}
	dir := folder(t, map[string]string{"index.html": "<p>home</p>"})
	for _, args := range [][]string{{"install", dir}, {"uninstall"}, {"run", dir}} {
		code, _, errOut := run(t.Context(), t, nil, append([]string{"service"}, args...)...)
		if code != 1 || !strings.Contains(errOut, "Windows only") {
			t.Errorf("service %v = %d %q, want 1 and the reason", args, code, errOut)
		}
	}
}
