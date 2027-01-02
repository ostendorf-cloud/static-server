// SPDX-License-Identifier: Apache-2.0

// Package value checks the values that an operator sets. A value ends up in
// HTML, JavaScript, JSON and text, so every type allows only characters that
// are not code in any of them. The server writes a value without escaping it.
package value

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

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

// Limits of the length of a value: bytes for an address and a path, characters for a text.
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
	if err := checkHost(u); err != nil {
		return nil, err
	}
	// The normal form must hold no escape either: the parser writes one for a character it dislikes.
	if err := plain(u.String(), maxURL); err != nil {
		return nil, err
	}
	return u, nil
}

// hostPattern is a plain host name: labels of lower case letters, digits and dashes.
var hostPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*$`)

// checkHost accepts a host name, an IPv4 address or an IPv6 address, and a port from 1 to 65535.
// A wildcard, an empty label and a port that is no number are refused.
func checkHost(u *url.URL) error {
	host := u.Hostname()
	if net.ParseIP(host) == nil && !hostPattern.MatchString(host) {
		return fmt.Errorf("%q has a host that is no plain host name or IP address", u.String())
	}
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return fmt.Errorf("%q has a port that is no number from 1 to 65535", u.String())
		}
	} else if strings.HasSuffix(u.Host, ":") {
		return fmt.Errorf("%q has an empty port", u.String())
	}
	return nil
}

// ParseSource checks a source of the content security policy: an origin, data: or blob:. With
// allowWildcard it also accepts one wildcard label in front of a host with at least two labels,
// such as https://*.example.com. The scheme-wide forms (https://*, https:, *) are never accepted.
func ParseSource(s string, allowWildcard bool) (string, error) {
	if s == "data:" || s == "blob:" {
		return s, nil
	}
	if allowWildcard {
		if scheme, rest, ok := strings.Cut(s, "://*."); ok && strings.Contains(rest, ".") {
			origin, err := ParseOrigin(scheme + "://" + rest)
			if err != nil {
				return "", err
			}
			return strings.Replace(origin, "://", "://*.", 1), nil
		}
	}
	return ParseOrigin(s)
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

// textPunctuation is every character that a text may hold besides letters, marks and digits.
const textPunctuation = " -_.,:@/+()!?#~*"

// ParseText checks a short plain text and returns it in the Unicode normal form C, without spaces
// at its ends. It allows letters, combining marks and digits of every language, the space and the
// characters - _ . , : @ / + ( ) ! ? # ~ * so that the text is safe in an HTML attribute, in a
// script string and in JSON without escaping.
func ParseText(s string) (string, error) {
	if !utf8.ValidString(s) {
		return "", fmt.Errorf("%q is not valid UTF-8", s)
	}
	// The checks read the normal form, because that is what the server writes.
	s = norm.NFC.String(s)
	if utf8.RuneCountInString(s) > maxText {
		return "", fmt.Errorf("is longer than %d characters", maxText)
	}
	for _, c := range s {
		if !unicode.In(c, unicode.L, unicode.M, unicode.Nd) && !strings.ContainsRune(textPunctuation, c) {
			return "", fmt.Errorf("%q has the character %q: text may hold letters and digits of every language, spaces and - _ . , : @ / + ( ) ! ? # ~ *", s, c)
		}
	}
	if token.ContainsMarker(s) {
		return "", fmt.Errorf("%q holds the marker of the placeholders", s)
	}
	return strings.TrimSpace(s), nil
}

// Split cuts a normalized public address into its origin and its path.
func Split(public string) (origin, basePath string) {
	u, err := url.Parse(public)
	if err != nil {
		return public, ""
	}
	return u.Scheme + "://" + u.Host, u.Path
}
