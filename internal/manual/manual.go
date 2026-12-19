// SPDX-License-Identifier: Apache-2.0

// Package manual writes the man page and the shell completions of the binary.
// Both come from the list of flags, so they cannot name a flag that the
// command line does not take.
package manual

import (
	"fmt"
	"strings"

	"github.com/ostendorf-cloud/static-server/internal/flags"
	"github.com/ostendorf-cloud/static-server/internal/settings"
)

// The shells that have a completion.
const (
	Bash = "bash"
	Zsh  = "zsh"
	Fish = "fish"
)

// Shells lists the shells that have a completion.
func Shells() []string { return []string{Bash, Zsh, Fish} }

// command is one command of the binary for the man page and the completions.
type command struct {
	name, synopsis, text string
}

var commands = []command{
	{flags.Serve, "serve [flags] [dir]", "Serves the site. With a directory it listens on 127.0.0.1:3000 and reads static-server.yaml inside the directory as the manifest."},
	{flags.Check, "check [flags] [dir]", "Validates the manifest, the settings and every file, as serve does, without listening."},
	{"healthcheck", "healthcheck", "Calls /healthz on the listen address of the server."},
	{"version", "version | --version", "Prints the version and the revision. The flag and the command print the same line."},
	{"help", "help | --help | -h", "Prints the usage."},
	{"man", "man", "Prints this page."},
	{"completion", "completion bash|zsh|fish", "Prints the completion of a shell."},
	{"service", "service install [--allow-any-path] [flags] dir | service uninstall", "Windows only. Registers the server as a service that starts serve with these flags and this directory at every boot, or stops and removes that service. The program, the directory and a named manifest must lie below the folder of installed programs, unless --allow-any-path is given."},
}

// option is one flag for the man page and the completions.
type option struct {
	name, placeholder, usage, variable string
	checkOnly                          bool
}

func options() []option {
	var out []option
	for _, f := range flags.Mirrors() {
		o := option{name: f.Name, placeholder: "value", usage: f.Usage, variable: settings.Prefix + f.Variable}
		if f.Boolean {
			o.placeholder = ""
		}
		out = append(out, o)
	}
	out = append(out,
		option{name: "var", placeholder: "name=value", usage: "value of a variable of the manifest, repeatable", variable: settings.VarPrefix + "<NAME>"},
		option{name: "deny-source-maps", usage: "fail when the site ships a source map", checkOnly: true},
	)
	return out
}

// roff writes a text for a man page: a backslash and a dash are escaped, and a line cannot start
// a request.
func roff(text string) string {
	text = strings.NewReplacer(`\`, `\e`, "-", `\-`, "\n", " ").Replace(text)
	if strings.HasPrefix(text, ".") || strings.HasPrefix(text, "'") {
		text = `\&` + text
	}
	return text
}

// Man returns the man page static-server(1).
func Man(version string) string {
	var b strings.Builder
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(&b, format+"\n", args...) }
	line(`.TH STATIC\-SERVER 1 "" "static\-server %s" "User Commands"`, roff(strings.ReplaceAll(version, `"`, "")))
	line(".SH NAME")
	line(`static\-server \- a small, hardened server for static sites and single page apps`)
	line(".SH SYNOPSIS")
	for _, c := range commands {
		line(".B static\\-server\n%s\n.br", roff(c.synopsis))
	}
	line(".SH DESCRIPTION")
	line("%s", roff("static-server serves the files of a site read-only, with a strict content security policy for every page. At start it writes the values of the operator into the files of a site that was built once."))
	line(".SH COMMANDS")
	for _, c := range commands {
		line(".TP\n.B %s\n%s", roff(c.synopsis), roff(c.text))
	}
	line(".SH OPTIONS")
	line("%s", roff("The commands serve and check take these flags. Each mirrors an environment variable and wins over it."))
	for _, o := range options() {
		name := `\-\-` + roff(o.name)
		if o.placeholder != "" {
			name += " " + `\fI` + roff(o.placeholder) + `\fR`
		}
		text := o.usage
		if o.variable != "" {
			text += " (" + o.variable + ")"
		}
		if o.checkOnly {
			text += " (check only)"
		}
		line(".TP\n.B %s\n%s", name, roff(text))
	}
	line(".SH EXIT STATUS")
	line("%s", roff("0 when fine, 1 when the command failed, 2 on wrong usage."))
	line(".SH SEE ALSO")
	line("%s", roff("The documentation at https://github.com/ostendorf-cloud/static-server"))
	return b.String()
}

// Completion returns the completion script of a shell.
func Completion(shell string) (string, error) {
	var names, flagsOf []string
	for _, c := range commands {
		names = append(names, c.name)
	}
	names = append(names, "--version", "--help", "-h")
	for _, o := range options() {
		flagsOf = append(flagsOf, "--"+o.name)
	}
	switch shell {
	case Bash:
		return fmt.Sprintf(bashScript, strings.Join(names, " "), strings.Join(flagsOf, " "), strings.Join(Shells(), " ")), nil
	case Zsh:
		return fmt.Sprintf(zshScript, strings.Join(names, " "), strings.Join(flagsOf, " "), strings.Join(Shells(), " ")), nil
	case Fish:
		return fishCompletion(), nil
	default:
		return "", fmt.Errorf("no completion for %q: use %s", shell, strings.Join(Shells(), ", "))
	}
}

const bashScript = `# bash completion for static-server
_static_server() {
    local cur="${COMP_WORDS[COMP_CWORD]}"
    if [ "$COMP_CWORD" -eq 1 ]; then
        COMPREPLY=($(compgen -W "%s" -- "$cur"))
        return
    fi
    case "${COMP_WORDS[1]}" in
        serve|check)
            case "$cur" in
                -*) COMPREPLY=($(compgen -W "%s" -- "$cur")) ;;
                *) COMPREPLY=($(compgen -d -- "$cur")) ;;
            esac
            ;;
        completion)
            COMPREPLY=($(compgen -W "%s" -- "$cur"))
            ;;
        service)
            COMPREPLY=($(compgen -W "install uninstall" -- "$cur"))
            ;;
    esac
}
complete -o filenames -F _static_server static-server
`

const zshScript = `#compdef static-server
# zsh completion for static-server
_static_server() {
    local -a commands flags shells
    commands=(%s)
    flags=(%s)
    shells=(%s)
    if (( CURRENT == 2 )); then
        compadd -a commands
        return
    fi
    case "${words[2]}" in
        serve|check)
            if [[ "${words[CURRENT]}" == -* ]]; then
                compadd -a flags
            else
                _files -/
            fi
            ;;
        completion)
            compadd -a shells
            ;;
        service)
            compadd install uninstall
            ;;
    esac
}
_static_server "$@"
`

func fishCompletion() string {
	var b strings.Builder
	line := func(format string, args ...any) { _, _ = fmt.Fprintf(&b, format+"\n", args...) }
	quote := func(s string) string { return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(s) + "'" }
	line("# fish completion for static-server")
	line("complete -c static-server -f")
	for _, c := range commands {
		line("complete -c static-server -n __fish_use_subcommand -a %s -d %s", c.name, quote(c.text))
	}
	line("complete -c static-server -n __fish_use_subcommand -l version -d 'Prints the version and the revision'")
	line("complete -c static-server -n __fish_use_subcommand -l help -s h -d 'Prints the usage'")
	for _, o := range options() {
		condition := "serve check"
		if o.checkOnly {
			condition = "check"
		}
		requires := ""
		if o.placeholder != "" {
			requires = " -r"
		}
		line("complete -c static-server -n '__fish_seen_subcommand_from %s' -l %s%s -d %s", condition, o.name, requires, quote(o.usage))
	}
	line("complete -c static-server -n '__fish_seen_subcommand_from serve check' -a '(__fish_complete_directories)'")
	line("complete -c static-server -n '__fish_seen_subcommand_from completion' -a %s", quote(strings.Join(Shells(), " ")))
	line("complete -c static-server -n '__fish_seen_subcommand_from service' -a 'install uninstall'")
	return b.String()
}
