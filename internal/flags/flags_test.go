// SPDX-License-Identifier: Apache-2.0

package flags_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/ostendorf-cloud/static-server/internal/flags"
)

func TestParse(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		command string
		args    []string
		want    flags.Result
	}{
		"nothing":     {flags.Serve, nil, flags.Result{Env: map[string]string{}}},
		"a directory": {flags.Serve, []string{"site"}, flags.Result{Dir: "site", Env: map[string]string{}}},
		"every flag": {
			flags.Serve,
			[]string{
				"--listen", "127.0.0.1:8080", "--metrics-listen=:9091", "--manifest", "m.yaml", "--mode", "spa",
				"--public-url", "https://example.com/app", "--noindex", "--behind-tls-proxy=false",
				"--tls-cert", "tls.crt", "--tls-key", "tls.key", "--log-level", "debug",
				"--var", "api_url=https://api.example.com/?a=b", "--var", "owner=",
			},
			flags.Result{Env: map[string]string{
				"STATIC_SERVER_LISTEN_ADDR":         "127.0.0.1:8080",
				"STATIC_SERVER_METRICS_LISTEN_ADDR": ":9091",
				"STATIC_SERVER_MANIFEST":            "m.yaml",
				"STATIC_SERVER_MODE":                "spa",
				"STATIC_SERVER_PUBLIC_URL":          "https://example.com/app",
				"STATIC_SERVER_NOINDEX":             "true",
				"STATIC_SERVER_BEHIND_TLS_PROXY":    "false",
				"STATIC_SERVER_TLS_CERT_FILE":       "tls.crt",
				"STATIC_SERVER_TLS_KEY_FILE":        "tls.key",
				"STATIC_SERVER_LOG_LEVEL":           "debug",
				"STATIC_SERVER_VAR_API_URL":         "https://api.example.com/?a=b",
				"STATIC_SERVER_VAR_OWNER":           "",
			}},
		},
		"flags after the directory": {
			flags.Serve,
			[]string{"--mode", "spa", "site", "--listen", ":8080"},
			flags.Result{Dir: "site", Env: map[string]string{"STATIC_SERVER_MODE": "spa", "STATIC_SERVER_LISTEN_ADDR": ":8080"}},
		},
		"a directory that looks like a flag": {
			flags.Serve,
			[]string{"--", "--listen"},
			flags.Result{Dir: "--listen", Env: map[string]string{}},
		},
		"single dash": {flags.Serve, []string{"-mode", "spa"}, flags.Result{Env: map[string]string{"STATIC_SERVER_MODE": "spa"}}},
		"check with its option": {
			flags.Check,
			[]string{"--deny-source-maps", "site"},
			flags.Result{Dir: "site", Env: map[string]string{}, DenySourceMaps: true},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := flags.Parse(tt.command, tt.args)
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("result (-want +got):\n%s", diff)
			}
		})
	}
}

func TestParseRejects(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		command string
		args    []string
		want    string
	}{
		"an unknown flag":              {flags.Serve, []string{"--dir", "x"}, "not defined"},
		"the option of check on serve": {flags.Serve, []string{"--deny-source-maps"}, "not defined"},
		"a flag without its value":     {flags.Serve, []string{"--listen"}, "needs an argument"},
		"a flag given twice":           {flags.Serve, []string{"--listen", ":1", "--listen", ":2"}, "given twice"},
		"a flag twice around the dir":  {flags.Serve, []string{"--mode", "spa", "site", "--mode", "site"}, "given twice"},
		"a boolean twice":              {flags.Serve, []string{"--noindex", "--noindex=false"}, "given twice"},
		"a boolean that is none":       {flags.Serve, []string{"--noindex=maybe"}, "true or false"},
		"two directories":              {flags.Serve, []string{"a", "b"}, "one directory"},
		"two directories around flags": {flags.Check, []string{"a", "--mode", "spa", "b"}, "one directory"},
		"an empty directory":           {flags.Serve, []string{""}, "empty"},
		"a null byte in the directory": {flags.Serve, []string{"a\x00b"}, "null byte"},
		"help":                         {flags.Serve, []string{"--help"}, "help"},
		"a variable without a value":   {flags.Serve, []string{"--var", "api_url"}, "name=value"},
		"a variable without a name":    {flags.Serve, []string{"--var", "=x"}, "the name"},
		"a variable in upper case":     {flags.Serve, []string{"--var", "API_URL=x"}, "the name"},
		"a variable of the server":     {flags.Serve, []string{"--var", "../LISTEN_ADDR=x"}, "the name"},
		"a variable with a line break": {flags.Serve, []string{"--var", "a\nb=x"}, "the name"},
		"a variable that is too long":  {flags.Serve, []string{"--var", strings.Repeat("a", 41) + "=x"}, "the name"},
		"a variable given twice":       {flags.Serve, []string{"--var", "a=1", "--var", "a=2"}, "given twice"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got, err := flags.Parse(tt.command, tt.args)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Parse = %+v, %v, want an error with %q", got, err, tt.want)
			}
		})
	}
}

// TestHelpNamesEveryFlag keeps the help complete: every flag with the variable it mirrors.
func TestHelpNamesEveryFlag(t *testing.T) {
	t.Parallel()
	help := flags.Help(flags.Check)
	for _, f := range flags.Mirrors() {
		if !strings.Contains(help, "--"+f.Name) || !strings.Contains(help, "STATIC_SERVER_"+f.Variable) {
			t.Errorf("the help does not name --%s with its variable:\n%s", f.Name, help)
		}
	}
	if !strings.Contains(help, "--var") || !strings.Contains(help, "--deny-source-maps") {
		t.Errorf("the help of check lacks --var or --deny-source-maps:\n%s", help)
	}
	if strings.Contains(flags.Help(flags.Serve), "--deny-source-maps") {
		t.Error("the help of serve names the option of check")
	}
}

// TestTheDocsNameEveryFlag reads the settings reference in both languages: every flag stands in
// the row of the variable it mirrors.
func TestTheDocsNameEveryFlag(t *testing.T) {
	t.Parallel()
	for _, page := range []string{
		filepath.Join("..", "..", "docs", "04.reference", "1.settings.md"),
		filepath.Join("..", "..", "docs", "de", "04.reference", "1.settings.md"),
	} {
		data, err := os.ReadFile(page) //nolint:gosec // A path of the repository.
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range flags.Mirrors() {
			var found bool
			for line := range strings.SplitSeq(string(data), "\n") {
				if strings.Contains(line, "`--"+f.Name+"`") && strings.Contains(line, "`STATIC_SERVER_"+f.Variable+"`") {
					found = true
				}
			}
			if !found {
				t.Errorf("%s: no row with --%s and STATIC_SERVER_%s", page, f.Name, f.Variable)
			}
		}
	}
}
