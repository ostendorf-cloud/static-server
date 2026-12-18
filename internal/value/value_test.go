// SPDX-License-Identifier: Apache-2.0

package value_test

import (
	"strings"
	"testing"

	"github.com/ostendorf-cloud/static-server/internal/value"
)

func TestParse(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		typ  value.Type
		in   string
		want string
		fail bool
	}{
		{"url", value.URL, "https://Example.com/a?b=c", "https://example.com/a?b=c", false},
		{"url with fragment", value.URL, "https://example.com/#a", "", true},
		{"url with user", value.URL, "https://user@example.com", "", true},
		{"url with script scheme", value.URL, "javascript:alert(1)", "", true},
		{"url with quote", value.URL, `https://example.com/"onload=x`, "", true},
		{"url with angle bracket", value.URL, "https://example.com/<b>", "", true},
		{"url with template", value.URL, "https://example.com/${x}", "", true},
		{"url with percent", value.URL, "https://example.com/%3C", "", true},
		{"url with non-ASCII host", value.URL, "https://exämple.com", "", true},
		{"url with marker", value.URL, "https://__SS_x__.invalid", "", true},
		{"url with newline", value.URL, "https://example.com/\nx", "", true},
		{"path", value.Path, "/app/", "/app", false},
		{"path with dot segment", value.Path, "/a/../b", "", true},
		{"path with hidden segment", value.Path, "/.well-known", "", true},
		{"path without slash", value.Path, "app", "", true},
		{"path with query", value.Path, "/a?b", "", true},
		{"text", value.Text, "Ostendorf Cloud (EU)", "Ostendorf Cloud (EU)", false},
		{"text with angle bracket", value.Text, "a<b", "", true},
		{"text with quote", value.Text, "it's", "", true},
		{"text with backslash", value.Text, `a\b`, "", true},
		{"text with dollar", value.Text, "$x", "", true},
		{"text with umlaut", value.Text, "Köln", "", true},
		{"text too long", value.Text, strings.Repeat("a", 201), "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := value.Parse(tt.typ, tt.in)
			if (err != nil) != tt.fail {
				t.Fatalf("Parse(%q) error = %v, want failure %v", tt.in, err, tt.fail)
			}
			if got != tt.want {
				t.Errorf("Parse(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestParsePublicURL(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in   string
		want string
		fail bool
	}{
		{"https://example.com", "https://example.com", false},
		{"https://example.com/app/", "https://example.com/app", false},
		{"http://localhost:3000", "http://localhost:3000", false},
		{"https://example.com/?a=b", "", true},
		{"https://example.com/?", "", true},
		{"https://example.com/.hidden", "", true},
		{"https://example.com/a//b", "", true},
		{"ftp://example.com", "", true},
	}
	for _, tt := range tests {
		got, err := value.ParsePublicURL(tt.in)
		if (err != nil) != tt.fail || got != tt.want {
			t.Errorf("ParsePublicURL(%q) = %q, %v; want %q, failure %v", tt.in, got, err, tt.want, tt.fail)
		}
	}
}

func TestParseOrigin(t *testing.T) {
	t.Parallel()
	if got, err := value.ParseOrigin("HTTPS://API.example.com/"); err != nil || got != "https://api.example.com" {
		t.Errorf("ParseOrigin = %q, %v", got, err)
	}
	if _, err := value.ParseOrigin("https://example.com/path"); err == nil {
		t.Error("ParseOrigin accepted a path")
	}
}

func TestSplit(t *testing.T) {
	t.Parallel()
	origin, base := value.Split("https://example.com/app")
	if origin != "https://example.com" || base != "/app" {
		t.Errorf("Split = %q, %q", origin, base)
	}
}
