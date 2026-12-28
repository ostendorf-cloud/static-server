// SPDX-License-Identifier: Apache-2.0

package serve_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func TestLanguageStart(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		fields []string
		want   string
	}{
		{"missing", nil, "en-US"},
		{"unsupported", []string{"fr"}, "en-US"},
		{"wildcard", []string{"*"}, "en-US"},
		{"bare", []string{"de"}, "de-DE"},
		{"mixed", []string{"dE-De"}, "de-DE"},
		{"duplicate variant", []string{"de-1901-1901,en;q=0.5"}, "en-US"},
		{"duplicate extension", []string{"de-u-ca-gregory-u-nu-latn,en;q=0.5"}, "en-US"},
		{"private use", []string{"de-1901-x-1901-u-u"}, "de-DE"},
		{"regional", []string{"de-AT"}, "de-DE"},
		{"weighted", []string{"de;q=0.5, en"}, "en-US"},
		{"fields", []string{"en;q=0.3", "de"}, "de-DE"},
		{"tie", []string{"de", "en"}, "de-DE"},
		{"invalid", []string{"en;q=1.1,en;q=0.9999,en;q=-1,en;foo,de;q=0.2"}, "de-DE"},
		{"zero", []string{"de;q=0"}, "en-US"},
		{"excluded", []string{"de-DE;q=0,de"}, "en-US"},
		{"excluded sibling", []string{"en-AU, en;q=0, de;q=0.5"}, "de-DE"},
		{"excluded sibling fallback", []string{"de-AT, de;q=0"}, "en-US"},
		{"lower sibling weight", []string{"en-AU, en;q=0.1, de;q=0.5"}, "de-DE"},
		{"long tag", []string{"de-x" + strings.Repeat("-a", 126) + ", en;q=0.5"}, "en-US"},
		{"specific", []string{"de-DE;q=0.1,de,en;q=0.5"}, "en-US"},
		{"override", []string{"de;q=0,de-DE"}, "de-DE"},
		{"wildcard with choice", []string{"*,de;q=0.2"}, "de-DE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			files := siteFiles()
			for _, lang := range []string{"en-US", "de-DE"} {
				files[lang+"/index.html"] = &fstest.MapFile{Data: []byte(lang)}
			}
			for _, base := range []string{"", "/docs"} {
				for _, mode := range []string{"site", "spa"} {
					h := build(t, files, "mode: "+mode, map[string]string{"PUBLIC_URL": "https://example.com" + base, "LANGUAGE_STARTS": "en-US=/en-US/,de-DE=/de-DE/", "DEFAULT_LANGUAGE": "en-US"})
					for _, method := range []string{"GET", "HEAD"} {
						req := httptest.NewRequestWithContext(t.Context(), method, base+"/?ref=a", nil)
						req.Header["Accept-Language"] = tc.fields
						w := httptest.NewRecorder()
						h.ServeHTTP(w, req)
						loc := w.Header().Get("Location")
						if w.Code != 307 || loc != base+"/"+tc.want+"/?ref=a" || w.Header().Get("Vary") != "Accept-Language" || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Content-Type-Options") != "nosniff" || method == "HEAD" && w.Body.Len() != 0 {
							t.Fatalf("%s %s: %d %v %q", mode, method, w.Code, w.Header(), w.Body)
						}
						if r := get(t, h, loc); r.Code != 200 || r.body != tc.want {
							t.Errorf("follow %s: %d %q", loc, r.Code, r.body)
						}
					}
				}
			}
		})
	}
}

func TestLanguageVariants(t *testing.T) {
	t.Parallel()
	for _, starts := range []string{"de-DE=/de,de-AT=/at,en=/en", "en=/en,de-AT=/at,de-DE=/de"} {
		h := build(t, siteFiles(), "", map[string]string{"LANGUAGE_STARTS": starts, "DEFAULT_LANGUAGE": "en"})
		for header, want := range map[string]string{"de": "/at", "de-DE": "/de", "de-AT;q=0,de": "/de", "de-CH": "/at"} {
			req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/?x=a#b", nil)
			req.Header.Set("Accept-Language", header)
			w := httptest.NewRecorder()
			w.Header().Set("Vary", "Origin")
			h.ServeHTTP(w, req)
			if w.Code != 307 || w.Header().Get("Location") != want+"?x=a%23b" || strings.Join(w.Header().Values("Vary"), ",") != "Origin,Accept-Language" {
				t.Errorf("%s: %d %v", header, w.Code, w.Header())
			}
		}
	}
}

func TestOnlyExactRootNegotiates(t *testing.T) {
	t.Parallel()
	files := siteFiles()
	files["en-US/index.html"] = &fstest.MapFile{Data: []byte("English")}
	env := map[string]string{"PUBLIC_URL": "https://example.com/docs"}
	off := build(t, files, "", env)
	env["LANGUAGE_STARTS"] = "en-US=/en-US/,de-DE=/de-DE/"
	env["DEFAULT_LANGUAGE"] = "en-US"
	on := build(t, files, "", env)
	request := func(h http.Handler, method, path string) *httptest.ResponseRecorder {
		req := httptest.NewRequestWithContext(t.Context(), method, path, nil)
		req.Header.Set("Accept-Language", "de")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		return w
	}
	if w := request(off, "GET", "/docs/"); w.Code != 200 || !strings.Contains(w.Body.String(), "home") {
		t.Fatal(w)
	}
	if w := request(on, "GET", "/docs/en-US/"); w.Code != 200 || w.Body.String() != "English" {
		t.Fatal(w)
	}
	for _, path := range []string{"/healthz", "/docs/healthz", "/docs", "/", "/docs//", "/docs/./", "/docs/%2e/", "/d%6fcs/", "/docs%2F", "/docs/assets/app.abc123.js", "/docs/guide", "/docs/guide/", "/docs/missing", "/docs/"} {
		method := "GET"
		if path == "/docs/" {
			method = "POST"
		}
		a, b := request(off, method, path), request(on, method, path)
		if a.Code != b.Code || a.Header().Get("Location") != b.Header().Get("Location") || a.Body.String() != b.Body.String() {
			t.Errorf("%s: %d vs %d", path, a.Code, b.Code)
		}
	}
}
