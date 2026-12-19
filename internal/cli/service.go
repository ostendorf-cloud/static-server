// SPDX-License-Identifier: Apache-2.0

package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ostendorf-cloud/static-server/internal/flags"
	"github.com/ostendorf-cloud/static-server/internal/settings"
	"github.com/ostendorf-cloud/static-server/internal/winsvc"
)

// commandService is the command of the Windows service.
const commandService = "service"

// flagAllowAnyPath lets `service install` register a program outside the folders of programs.
const flagAllowAnyPath = "--allow-any-path"

// maxFailureText is how much of the output of a failed start goes to the event log.
const maxFailureText = 4096

// serviceCommand runs `service install`, `service uninstall` and `service run`. The last one is
// what the service control manager starts.
func serviceCommand(ctx context.Context, args []string, p Process) int {
	fail := func(err error) int {
		_, _ = fmt.Fprintf(p.Stderr, "static-server service: %v\n", err)
		return 1
	}
	if len(args) == 0 {
		_, _ = fmt.Fprintln(p.Stderr, usage)
		return 2
	}
	switch args[0] {
	case "install":
		// The one flag of the install itself. It is no flag of the server and is not handed on.
		serveArgs := slices.DeleteFunc(slices.Clone(args[1:]), func(arg string) bool { return arg == flagAllowAnyPath })
		anyPath := len(serveArgs) != len(args[1:])
		parsed, err := checkServiceArgs(serveArgs)
		if err != nil {
			_, _ = fmt.Fprintf(p.Stderr, "static-server service install: %v\n%s\n", err, usage)
			return 2
		}
		exe, err := os.Executable()
		if err != nil {
			return fail(fmt.Errorf("find the program: %w", err))
		}
		// Windows starts the program of a service at every boot, and the service takes its
		// settings from the manifest and its content from the site directory. In a folder that a
		// normal user can write, that user could put something else in their place.
		if !anyPath && winsvc.Supported {
			places := []struct{ what, path string }{{"program", exe}, {"site directory", parsed.Dir}}
			if manifest := parsed.Env[settings.Prefix+"MANIFEST"]; manifest != "" {
				places = append(places, struct{ what, path string }{"manifest", manifest})
			}
			for _, place := range places {
				if err := winsvc.CheckLocation(place.what, place.path); err != nil {
					return fail(fmt.Errorf("%w. Move it there, or pass %s when only administrators can write its folder", err, flagAllowAnyPath))
				}
			}
		}
		if err := winsvc.Install(exe, append([]string{commandService, "run"}, serveArgs...)); err != nil {
			return fail(err)
		}
		_, _ = fmt.Fprintf(p.Stdout, "installed the service %s\n", winsvc.Name)
	case "uninstall":
		if len(args) != 1 {
			_, _ = fmt.Fprintln(p.Stderr, usage)
			return 2
		}
		if err := winsvc.Uninstall(ctx); err != nil {
			return fail(err)
		}
		_, _ = fmt.Fprintf(p.Stdout, "removed the service %s\n", winsvc.Name)
	case "run":
		// A service has no console. What a failed start says goes to the event log.
		err := winsvc.Run(func(ctx context.Context) (int, string) {
			var said bytes.Buffer
			quiet := p
			quiet.Stderr, quiet.Terminal = &said, false
			code := Run(ctx, append([]string{flags.Serve}, args[1:]...), quiet)
			text := said.String()
			if len(text) > maxFailureText {
				text = text[:maxFailureText]
			}
			return code, text
		})
		if err != nil {
			return fail(err)
		}
	default:
		_, _ = fmt.Fprintln(p.Stderr, usage)
		return 2
	}
	return 0
}

// checkServiceArgs validates the command line of the service before it is installed, so a
// service that cannot start is not registered. The service starts in a directory of the system,
// so its directory must be an absolute path, and so must every file a flag names.
func checkServiceArgs(args []string) (flags.Result, error) {
	parsed, err := flags.Parse(flags.Serve, args)
	if err != nil {
		return parsed, err
	}
	return parsed, checkServiceSettings(parsed)
}

// checkServiceSettings applies the rules of a service to a parsed command line.
func checkServiceSettings(parsed flags.Result) error {
	if parsed.Dir == "" || !filepath.IsAbs(parsed.Dir) {
		return errors.New("needs the site directory as an absolute path")
	}
	for _, name := range []string{"MANIFEST", "TLS_CERT_FILE", "TLS_KEY_FILE"} {
		if path := parsed.Env[settings.Prefix+name]; path != "" && !filepath.IsAbs(path) {
			return fmt.Errorf("%s must be an absolute path", strings.ToLower(strings.ReplaceAll(name, "_", " ")))
		}
	}
	// Every local user can read the command line of a service. A value belongs into the manifest,
	// whose file has rights of its own.
	for name := range parsed.Env {
		if strings.HasPrefix(name, settings.VarPrefix) {
			return errors.New("a service takes no --var, because every local user can read its command line: set the value as `default` of the variable in the manifest and name the manifest with --manifest")
		}
	}
	if parsed.Env[settings.Prefix+"WATCH"] == "true" || parsed.Env[settings.Prefix+"SOCKET_ACTIVATION"] == "true" {
		return errors.New("a service takes neither --watch nor --socket-activation")
	}
	// The settings are loaded once as the service will load them. The service does not see the
	// variables of this shell, so only the flags count.
	in := input{env: maps.Clone(parsed.Env), dir: parsed.Dir}
	if _, err := load(in, settings.Options{}); err != nil {
		return err
	}
	return nil
}
