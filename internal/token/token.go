// SPDX-License-Identifier: Apache-2.0

// Package token defines the placeholders that a build writes into a site and
// that the server replaces when the container starts.
//
// A site is built once. In place of everything an operator chooses at start,
// the build writes a token:
//
//   - Base stands for the base path of the site: "" at the root of a host,
//     "/app" below a path. A build tool usually takes it as its base URL with a
//     trailing slash.
//   - A value token has the form of an address: https://__ss_<name>__.invalid.
//     It stands for the value of the variable <name>. The origin of the site is
//     the built-in variable "origin".
//
// A value token looks like an address so that build tools that check an address
// accept it.
package token

import (
	"bytes"
	"regexp"
	"strings"
)

const (
	// Marker starts every placeholder. No build writes it by chance.
	Marker = "__ss_"
	// MarkerEncoded is the marker with its underscores as percent escapes.
	MarkerEncoded = "%5F%5Fss"
	// Base is the placeholder of the base path.
	Base = "/__ss_base__"

	valuePrefix = "https://__ss_"
	valueSuffix = "__.invalid"
)

// Reserved names are built in and cannot be declared as variables.
const (
	NameOrigin = "origin"
	NameBase   = "base"
)

// NamePattern is the form of the name of a variable.
var NamePattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

// sentinel stands for a literal marker while a file is being processed. It holds no marker, so the
// check for left placeholders does not see it, and a file never holds it on disk.
const sentinel = "\x00ss\x00"

// escaped matches the escape of a literal marker: __ss, one or more asterisks and an underscore.
var escaped = regexp.MustCompile(`__ss(\*+)_`)

// HasSentinel reports whether data holds the private text that stands for a literal marker. A file
// never holds it, so the server refuses a file that does: it could forge an escape.
func HasSentinel(data []byte) bool { return bytes.Contains(data, []byte(sentinel)) }

// Escape turns the written escapes into text that the replacement leaves alone. A text that must
// show a marker, such as the documentation of this server, writes `__ss*_` for `__ss_`. Each
// further asterisk shows one more: `__ss**_` is the text `__ss*_`.
func Escape(data []byte) []byte {
	return escaped.ReplaceAllFunc(data, func(match []byte) []byte {
		stars := match[len("__ss") : len(match)-1]
		if len(stars) == 1 {
			return []byte(sentinel)
		}
		return []byte("__ss" + string(stars[1:]) + "_")
	})
}

// Unescape writes the literal markers back, after the check for left placeholders.
func Unescape(data []byte) []byte {
	return bytes.ReplaceAll(data, []byte(sentinel), []byte(Marker))
}

// Value returns the placeholder of the variable name.
func Value(name string) string { return valuePrefix + name + valueSuffix }

// ContainsMarker reports whether s holds the marker in any case.
func ContainsMarker(s string) bool {
	return strings.Contains(strings.ToLower(s), Marker)
}

// Leftover returns the first placeholder found in data, or "".
func Leftover(data []byte) string {
	for _, marker := range []string{Marker, MarkerEncoded, Base} {
		if i := bytes.Index(data, []byte(marker)); i >= 0 {
			end := min(i+len(marker)+24, len(data))
			return string(data[i:end])
		}
	}
	return ""
}

// HasPlaceholder reports whether data holds a marker or the base placeholder.
func HasPlaceholder(data []byte) bool {
	return bytes.Contains(data, []byte(Marker)) || bytes.Contains(data, []byte(MarkerEncoded))
}

// HasEscape reports whether data holds the escape of a literal marker.
func HasEscape(data []byte) bool { return escaped.Match(data) }

// Present reports whether data may hold a placeholder.
func Present(data []byte) bool {
	return bytes.Contains(data, []byte(Marker)) || bytes.Contains(data, []byte(Base)) ||
		bytes.Contains(data, []byte(MarkerEncoded)) || bytes.Contains(data, []byte("__ss*"))
}
