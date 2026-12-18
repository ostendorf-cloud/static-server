// SPDX-License-Identifier: Apache-2.0

// Package value checks the values that an operator sets. A value ends up in
// HTML, JavaScript, JSON and text, so every type allows only the characters
// that are plain in all of them.
package value

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/ostendorf-cloud/static-server/internal/token"
)

// Type is the type of a variable.
type Type string

// The types of a variable.
const (
	// URL is an absolute http or https address. A path and a query are allowed.
	URL Type = "url"
	// Path is a path of plain segments, such as /app.
	Path Type = "path"
	// Text is a short plain text.
	Text Type = "text"
)

// Limits of the length of a value, in bytes.
const (
	maxURL  = 2048
	maxPath = 255
	maxText = 200
)

// Valid reports whether t is a known type.
func Valid(t Type) bool { return t == URL || t == Path || t == Text }

// pathPattern is a path of plain segments. Every segment starts with a letter
// or a digit, so no segment is a dot segment or a hidden name.
var pathPattern = regexp.MustCompile(`^(/[A-Za-z0-9][A-Za-z0-9._~-]*)+$`)

// Parse checks s against the type t and returns it in its normal form. An
// empty s is not a value: the caller treats it as unset.
func Parse(t Type, s string) (string, error) {
	switch t {
	case URL:
		return ParseURL(s)
	case Path:
		return ParsePath(s)
	case Text:
		return ParseText(s)
	}
	return "", fmt.Errorf("unknown type %q", t)
}

func plain(s string, limit int) error {
	if len(s) > limit {
		return fmt.Errorf("is longer than %d bytes", limit)
	}
	for _, c := range s {
		if c == '%' || c > unicode.MaxASCII || c < 0x20 || c == 0x7f {
			return fmt.Errorf("%q has a control character, a percent escape or a non-ASCII character: write a host in its ASCII (punycode) form", s)
		}
	}
	if token.ContainsMarker(s) {
		return fmt.Errorf("%q holds the marker of the placeholders", s)
	}
	return nil
}

const urlForbidden = " \t\r\n;,'\"\\<>&`${}"

func parseAddress(s string, allowQuery bool) (*url.URL, error) {
	if err := plain(s, maxURL); err != nil {
		return nil, err
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.Fragment != "" || u.User != nil || strings.ContainsAny(s, urlForbidden) ||
		(!allowQuery && (u.RawQuery != "" || u.ForceQuery)) {
		return nil, fmt.Errorf("%q is not an address like https://example.com/page", s)
	}
	u.Scheme = strings.ToLower(u.Scheme)
	u.Host = strings.ToLower(u.Host)
	// The normal form must hold no escape either: the parser writes one for a character it dislikes.
	if err := plain(u.String(), maxURL); err != nil {
		return nil, err
	}
	return u, nil
}

// ParseURL checks an absolute http or https address without user and
// fragment. A path and a query are allowed. It returns the address with the
// scheme and the host in lower case.
func ParseURL(s string) (string, error) {
	u, err := parseAddress(s, true)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

// ParsePublicURL checks the public address of a site: an http or https
// address with an optional path of plain segments, no query and no fragment.
// It returns it without a trailing slash.
func ParsePublicURL(s string) (string, error) {
	u, err := parseAddress(s, false)
	if err != nil {
		return "", err
	}
	if trimmed := strings.TrimRight(u.Path, "/"); trimmed != "" && !pathPattern.MatchString(trimmed) {
		return "", fmt.Errorf("%q has a path that is not made of plain segments: use letters, digits, dot, dash, underscore and tilde, and start every segment with a letter or a digit", s)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// ParseOrigin checks that s is an origin like https://api.example.com and
// returns it in lower case. A trailing slash is accepted and dropped.
func ParseOrigin(s string) (string, error) {
	u, err := parseAddress(s, false)
	if err != nil {
		return "", err
	}
	if u.Path != "" && u.Path != "/" {
		return "", fmt.Errorf("%q is not an origin like https://api.example.com", s)
	}
	return u.Scheme + "://" + u.Host, nil
}

// ParsePath checks a path of plain segments and returns it without a trailing
// slash.
func ParsePath(s string) (string, error) {
	if err := plain(s, maxPath); err != nil {
		return "", err
	}
	trimmed := strings.TrimRight(s, "/")
	if !pathPattern.MatchString(trimmed) {
		return "", fmt.Errorf("%q is not a path of plain segments like /app: use letters, digits, dot, dash, underscore and tilde, and start every segment with a letter or a digit", s)
	}
	return trimmed, nil
}

// ParseText checks a short plain ASCII text. It allows letters, digits, spaces and
// the characters - _ . , : @ / + ( ) ! ? # = ~ * so that the text is safe in
// an HTML attribute, in a script string and in JSON without escaping.
func ParseText(s string) (string, error) {
	if err := plain(s, maxText); err != nil {
		return "", err
	}
	for _, c := range s {
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
		if !letter && !strings.ContainsRune(" -_.,:@/+()!?#=~*", c) {
			return "", fmt.Errorf("%q has the character %q: text may hold ASCII letters, digits, spaces and - _ . , : @ / + ( ) ! ? # = ~ *", s, c)
		}
	}
	return strings.TrimSpace(s), nil
}

// Split cuts a normalised public address into its origin and its path.
func Split(public string) (origin, basePath string) {
	u, err := url.Parse(public)
	if err != nil {
		return public, ""
	}
	return u.Scheme + "://" + u.Host, u.Path
}
