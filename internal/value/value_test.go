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
		{"path with non-ASCII letter", value.Path, "/köln", "", true},
		{"text", value.Text, "Ostendorf Cloud (EU)", "Ostendorf Cloud (EU)", false},
		{"text with angle bracket", value.Text, "a<b", "", true},
		{"text with quote", value.Text, "it's", "", true},
		{"text with backslash", value.Text, `a\b`, "", true},
		{"text with dollar", value.Text, "$x", "", true},
		{"text with umlaut", value.Text, "Köln", "Köln", false},
		{"text too long", value.Text, strings.Repeat("a", 201), "", true},
		{"text with equals sign", value.Text, "a=b", "", true},
		{"url with a wildcard host", value.URL, "https://*", "", true},
		{"url with a port out of range", value.URL, "https://example.com:99999", "", true},
		{"url with port zero", value.URL, "https://example.com:0", "", true},
		{"url with an empty port", value.URL, "https://example.com:", "", true},
		{"url with an underscore host", value.URL, "https://a_b.example.com", "", true},
		{"url with an IPv6 host", value.URL, "http://[::1]:8080/x", "http://[::1]:8080/x", false},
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

func TestParseTextAcceptsEveryLanguage(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, in, want string }{
		{"name with umlaut", "Müller", "Müller"},
		{"street with sharp s", "Musterstraße 1", "Musterstraße 1"},
		{"Polish", "Łódź", "Łódź"},
		{"Greek", "Γιώργος Παπαδόπουλος", "Γιώργος Παπαδόπουλος"},
		{"digits of another script", "١٢", "١٢"},
		{"mark without a composed form", "q\u0308", "q\u0308"},
		{"decomposed letter", "Ko\u0308ln", "K\u00f6ln"},
		{"spaces at the ends", " Köln ", "Köln"},
		{"every punctuation", "a -_.,:@/+()!?#~*", "a -_.,:@/+()!?#~*"},
		{"as many characters as allowed", strings.Repeat("ü", 200), strings.Repeat("ü", 200)},
		{"as many characters as allowed once composed", strings.Repeat("u\u0308", 200), strings.Repeat("ü", 200)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got, err := value.ParseText(tt.in); err != nil || got != tt.want {
				t.Errorf("ParseText(%+q) = %+q, %v; want %+q", tt.in, got, err, tt.want)
			}
		})
	}
}

func TestParseTextRefusesWhatIsNotPlain(t *testing.T) {
	t.Parallel()
	const character, marker = "has the character", "holds the marker"
	tests := []struct{ name, in, reason string }{
		{"ampersand", "ü&b", character},
		{"less than", "ü<b", character},
		{"greater than", "ü>b", character},
		{"double quote", `ü"b`, character},
		{"single quote", "ü'b", character},
		{"backslash", `ü\b`, character},
		{"backtick", "ü`b", character},
		{"equals sign", "ü=b", character},
		{"dollar", "ü$b", character},
		{"percent", "ü%b", character},
		{"semicolon", "ü;b", character},
		{"opening brace", "ü{b", character},
		{"closing brace", "ü}b", character},
		{"newline", "ü\nb", character},
		{"newline at the end", "ü\n", character},
		{"NUL", "ü\x00b", character},
		{"next line U+0085", "ü\u0085b", character},
		{"zero width space U+200B", "ü\u200bb", character},
		{"right-to-left override U+202E", "ü\u202eb", character},
		{"line separator U+2028", "ü\u2028b", character},
		{"paragraph separator U+2029", "ü\u2029b", character},
		{"no-break space U+00A0", "ü\u00a0b", character},
		// Normal form C turns this one into a backtick.
		{"Greek varia U+1FEF", "ü\u1fefb", character},
		{"invalid UTF-8", "\xff", "is not valid UTF-8"},
		{"marker", "__ss_", marker},
		{"marker in upper case", "__SS_", marker},
		{"marker next to a letter", "ü__ss_ü", marker},
		{"too many characters", strings.Repeat("ü", 201), "is longer than 200 characters"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got, err := value.ParseText(tt.in); err == nil || got != "" || !strings.Contains(err.Error(), tt.reason) {
				t.Errorf("ParseText(%+q) = %+q, %v; want an error with %q", tt.in, got, err, tt.reason)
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

func TestParseSource(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in       string
		wildcard bool
		want     string
		fail     bool
	}{
		{"https://api.example.com", false, "https://api.example.com", false},
		{"data:", false, "data:", false},
		{"https://*", true, "", true},
		{"https:", true, "", true},
		{"*", true, "", true},
		{"https://*.example.com", false, "", true},
		{"https://*.example.com", true, "https://*.example.com", false},
		{"https://*.com", true, "", true},
		{"https://*.*.example.com", true, "", true},
		{"https://api.example.com:99999", false, "", true},
	}
	for _, tt := range tests {
		got, err := value.ParseSource(tt.in, tt.wildcard)
		if (err != nil) != tt.fail || got != tt.want {
			t.Errorf("ParseSource(%q, %v) = %q, %v; want %q, failure %v", tt.in, tt.wildcard, got, err, tt.want, tt.fail)
		}
	}
}
