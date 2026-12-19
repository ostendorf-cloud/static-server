// SPDX-License-Identifier: Apache-2.0

// Package flags reads the command line of `serve` and `check`. Every flag
// mirrors one environment variable of the server, so the flags become
// variables and the settings are validated in one place. A flag wins over the
// environment.
package flags

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/ostendorf-cloud/static-server/internal/settings"
)

// Commands that take flags.
const (
	Serve = "serve"
	Check = "check"
)

// Flag is one flag and the variable it mirrors.
type Flag struct {
	// Name is the flag without its dashes.
	Name string
	// Variable is the name of the variable without the prefix of the server.
	Variable string
	// Boolean marks a flag that takes no value.
	Boolean bool
	// Usage is one line for the help.
	Usage string
}

// mirrors lists the flags of both commands.
var mirrors = []Flag{
	{Name: "listen", Variable: "LISTEN_ADDR", Usage: "address of the site, as host:port or :port"},
	{Name: "metrics-listen", Variable: "METRICS_LISTEN_ADDR", Usage: "address of the metrics endpoint, off without it"},
	{Name: "manifest", Variable: "MANIFEST", Usage: "path of the manifest"},
	{Name: "mode", Variable: "MODE", Usage: "site or spa"},
	{Name: "public-url", Variable: "PUBLIC_URL", Usage: "public address of the site with its path"},
	{Name: "noindex", Variable: "NOINDEX", Boolean: true, Usage: "send X-Robots-Tag: noindex, nofollow"},
	{Name: "behind-tls-proxy", Variable: "BEHIND_TLS_PROXY", Boolean: true, Usage: "a proxy ends TLS in front of the server"},
	{Name: "tls-cert", Variable: "TLS_CERT_FILE", Usage: "certificate file, set together with --tls-key"},
	{Name: "tls-key", Variable: "TLS_KEY_FILE", Usage: "key file"},
	{Name: "redirect-listen", Variable: "REDIRECT_LISTEN_ADDR", Usage: "address of a plain HTTP listener that only redirects to HTTPS, off without it"},
	{Name: "redirect-hosts", Variable: "REDIRECT_HOSTS", Usage: "hosts the redirect listener may send a visitor to, separated by commas"},
	{Name: "socket-activation", Variable: "SOCKET_ACTIVATION", Boolean: true, Usage: "take the listeners from systemd"},
	{Name: "watch", Variable: "WATCH", Boolean: true, Usage: "read the site again when its files change, for local development on a loopback address"},
	{Name: "max-site-mib", Variable: "MAX_SITE_MIB", Usage: "bound of the site in memory in MiB, 1024 by default"},
	{Name: "log-level", Variable: "LOG_LEVEL", Usage: "debug, info, warn or error"},
	{Name: "log-format", Variable: "LOG_FORMAT", Usage: "json or text, by default text on a terminal and json anywhere else"},
}

// Names of the flags that mirror no single variable.
const (
	nameVar            = "var"
	nameDenySourceMaps = "deny-source-maps"
	usageVar           = "value of a variable of the manifest, as name=value, repeatable"
	usageDenyMaps      = "fail when the site ships a source map"
)

// maxVarName is the longest name of a variable that the manifest allows.
const maxVarName = 40

// Mirrors returns the flags that mirror a variable, for the help and the documentation.
func Mirrors() []Flag { return append([]Flag(nil), mirrors...) }

// Result is what a command line says.
type Result struct {
	// Dir is the directory argument, or "" without one.
	Dir string
	// Env holds the variables that the flags set, by their full name.
	Env map[string]string
	// DenySourceMaps is the option of `check`.
	DenySourceMaps bool
}

// once is a flag that may be given one time. A second one is an error, so a command line never
// holds two answers to one question.
type once struct {
	boolean bool
	value   string
	set     bool
}

func (o *once) String() string { return o.value }

func (o *once) IsBoolFlag() bool { return o.boolean }

func (o *once) Set(v string) error {
	if o.set {
		return errors.New("given twice")
	}
	if o.boolean {
		b, err := strconv.ParseBool(v)
		if err != nil {
			return errors.New("must be true or false")
		}
		v = strconv.FormatBool(b)
	}
	o.value, o.set = v, true
	return nil
}

// variables collects the values of --var by the name of their variable.
type variables map[string]string

func (v variables) String() string { return "" }

func (v variables) Set(entry string) error {
	name, value, found := strings.Cut(entry, "=")
	if !found {
		return errors.New("must be name=value")
	}
	if !validVarName(name) {
		return errors.New("the name has lower case letters, digits and underscores, starts with a letter and has at most 40 characters")
	}
	key := settings.VarPrefix + strings.ToUpper(name)
	if _, twice := v[key]; twice {
		return fmt.Errorf("%s is given twice", name)
	}
	v[key] = value
	return nil
}

// validVarName applies the rule of the manifest for the name of a variable.
func validVarName(name string) bool {
	if name == "" || len(name) > maxVarName || name[0] < 'a' || name[0] > 'z' {
		return false
	}
	for _, c := range name {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '_' {
			return false
		}
	}
	return true
}

// Parse reads the arguments that follow the command. Flags may stand before and after the
// directory. It reports an error for an unknown flag, a flag given twice, a second argument and
// an argument that cannot be a directory.
func Parse(command string, args []string) (Result, error) {
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	values := make([]*once, len(mirrors))
	for i, m := range mirrors {
		values[i] = &once{boolean: m.Boolean}
		fs.Var(values[i], m.Name, m.Usage)
	}
	vars := variables{}
	fs.Var(vars, nameVar, usageVar)
	deny := &once{boolean: true}
	if command == Check {
		fs.Var(deny, nameDenySourceMaps, usageDenyMaps)
	}

	var result Result
	rest, dirs := args, 0
	for {
		if err := fs.Parse(rest); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return Result{}, errors.New("help requested")
			}
			return Result{}, err //nolint:wrapcheck // The message of the flag package names the flag.
		}
		rest = fs.Args()
		if len(rest) == 0 {
			break
		}
		if dirs++; dirs > 1 {
			return Result{}, fmt.Errorf("unexpected argument %q: the command takes one directory", rest[0])
		}
		result.Dir, rest = rest[0], rest[1:]
		if result.Dir == "" || strings.ContainsRune(result.Dir, 0) {
			return Result{}, errors.New("the directory argument is empty or holds a null byte")
		}
	}

	result.Env = map[string]string(vars)
	for i, m := range mirrors {
		if values[i].set {
			result.Env[settings.Prefix+m.Variable] = values[i].value
		}
	}
	result.DenySourceMaps = deny.value == "true"
	return result, nil
}

// Help returns the flags of a command, one per line.
func Help(command string) string {
	var b strings.Builder
	line := func(name, placeholder, usage string) {
		_, _ = fmt.Fprintf(&b, "  --%-24s %s\n", name+placeholder, usage)
	}
	for _, m := range mirrors {
		placeholder := " <value>"
		if m.Boolean {
			placeholder = ""
		}
		line(m.Name, placeholder, m.Usage+" ("+settings.Prefix+m.Variable+")")
	}
	line(nameVar, " <name>=<value>", usageVar+" ("+settings.VarPrefix+"<NAME>)")
	if command == Check {
		line(nameDenySourceMaps, "", usageDenyMaps)
	}
	return b.String()
}
