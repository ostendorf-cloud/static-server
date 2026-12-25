// SPDX-License-Identifier: Apache-2.0

// Package csp builds the Content-Security-Policy of every HTML document. The
// policy of a document holds the SHA-256 hash of each inline script it carries
// and of each inline style of the whole site, so it never needs unsafe-inline or
// unsafe-eval. A style attribute counts only for its own document.
package csp

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"path"
	"strings"

	"golang.org/x/net/html"
)

// MaxPolicy is the length in bytes that a policy may reach with the inline
// styles of other documents. A policy that its own document makes longer is not cut.
const MaxPolicy = 8 << 10

// Options is what the manifest adds to the base policy.
type Options struct {
	// Connect lists origins besides 'self' for connect-src. Each also allows its websocket form.
	Connect []string
	// Img lists sources besides 'self' and data: for img-src.
	Img []string
	// WASM allows WebAssembly in script-src, and no eval of text.
	WASM bool
	// StyleAttributes lets the hashes of the style attributes of a document count.
	StyleAttributes bool
}

// Hashes holds the CSP hashes of the inline code of one HTML document.
type Hashes struct {
	Scripts []string
	Styles  []string
	// StyleAttrs holds the hashes of the values of style attributes.
	StyleAttrs []string
}

// Document is what the server knows about one HTML file from its bytes.
type Document struct {
	CSP  string
	ETag string
	// OwnStylesOnly says that the inline styles of the whole site do not fit into
	// MaxPolicy, so the policy allows only the styles of this document.
	OwnStylesOnly bool
}

// hashSource returns the CSP source of the SHA-256 hash of body.
func hashSource(body []byte) string {
	sum := sha256.Sum256(body)
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// HashInline parses an HTML document and returns the SHA-256 CSP source of
// every inline script and inline style, and with styleAttrs every style
// attribute. A script with a src attribute is external and needs no hash.
func HashInline(doc io.Reader, styleAttrs bool) (Hashes, error) {
	var out Hashes
	z := html.NewTokenizer(doc)
	for {
		switch z.Next() {
		case html.ErrorToken:
			if err := z.Err(); !errors.Is(err, io.EOF) {
				return Hashes{}, fmt.Errorf("parse html: %w", err)
			}
			return out, nil
		case html.SelfClosingTagToken:
			if tag, _ := hashAttributes(z, styleAttrs, &out); tag == "script" || tag == "style" {
				// A browser ignores the slash and reads the code that follows as the content of
				// the element, in a mode that the tokenizer does not enter. The hash could not
				// match, so the document is refused.
				return Hashes{}, fmt.Errorf("a self-closing %s tag: a browser ignores the slash, write an end tag", tag)
			}
		case html.StartTagToken:
			tag, external := hashAttributes(z, styleAttrs, &out)
			if tag != "script" && tag != "style" {
				continue
			}
			body := readRawText(z)
			if external || len(bytes.TrimSpace(body)) == 0 {
				continue
			}
			if bytes.ContainsRune(body, '\r') {
				// A browser turns a carriage return into a line feed before it
				// hashes the code, so the hash of the raw bytes would not match.
				return Hashes{}, fmt.Errorf("an inline %s contains a carriage return: use line feeds only", tag)
			}
			if bytes.IndexByte(body, 0) >= 0 {
				// A browser turns a null byte into the replacement character before it hashes
				// the code, so the hash of the raw bytes would not match.
				return Hashes{}, fmt.Errorf("an inline %s contains a null byte", tag)
			}
			source := hashSource(body)
			if tag == "script" {
				out.Scripts = appendUnique(out.Scripts, source)
			} else {
				out.Styles = appendUnique(out.Styles, source)
			}
		case html.TextToken, html.EndTagToken, html.CommentToken, html.DoctypeToken:
			// Only tags with code or attributes carry something to hash.
		}
	}
}

// hashAttributes reads the attributes of the current tag. It adds the hash of
// every style attribute to out when asked, and reports the name of the tag and
// whether it is a script with a src attribute.
func hashAttributes(z *html.Tokenizer, styleAttrs bool, out *Hashes) (tag string, external bool) {
	name, hasAttr := z.TagName()
	tag = string(name)
	for hasAttr {
		var key, val []byte
		key, val, hasAttr = z.TagAttr()
		switch {
		case tag == "script" && string(key) == "src" && len(bytes.TrimSpace(val)) > 0:
			external = true
		case styleAttrs && string(key) == "style" && len(val) > 0:
			// The tokenizer turns a carriage return into a line feed, as a browser does.
			out.StyleAttrs = appendUnique(out.StyleAttrs, hashSource(val))
		}
	}
	return tag, external
}

// readRawText returns the raw text between a start tag of a raw text element
// and its end tag. The browser hashes exactly these bytes.
func readRawText(z *html.Tokenizer) []byte {
	var body []byte
	for {
		switch z.Next() {
		case html.TextToken:
			body = append(body, z.Raw()...)
		case html.ErrorToken, html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken, html.CommentToken, html.DoctypeToken:
			return body
		}
	}
}

func appendUnique(list []string, s string) []string {
	for _, v := range list {
		if v == s {
			return list
		}
	}
	return append(list, s)
}

// Policy builds the policy for the options and the hashes of one document. It
// never contains unsafe-inline or unsafe-eval.
func Policy(o Options, h Hashes) string {
	connect := []string{"'self'"}
	for _, origin := range o.Connect {
		connect = append(connect, origin)
		if ws := websocketOrigin(origin); ws != "" {
			connect = append(connect, ws)
		}
	}
	images := append([]string{"'self'", "data:"}, o.Img...)
	scriptSources := []string{"'self'"}
	if o.WASM {
		// WebAssembly runs, and the text of a script is never evaluated.
		scriptSources = append(scriptSources, "'wasm-unsafe-eval'")
	}
	directives := []string{
		"default-src 'self'",
		"script-src " + strings.Join(append(scriptSources, h.Scripts...), " "),
		"style-src " + strings.Join(append([]string{"'self'"}, h.Styles...), " "),
	}
	if o.StyleAttributes {
		// A hash covers an attribute only together with unsafe-hashes. The empty style
		// is always allowed: a script sets it to clear a style, and it styles nothing.
		attrs := append([]string{"'unsafe-hashes'", hashSource(nil)}, h.StyleAttrs...)
		directives = append(directives, "style-src-attr "+strings.Join(attrs, " "))
	}
	directives = append(directives,
		"img-src "+strings.Join(images, " "),
		"connect-src "+strings.Join(connect, " "),
		"font-src 'self'",
		"worker-src 'self'",
		"manifest-src 'self'",
		"object-src 'none'",
		"frame-ancestors 'none'",
		"base-uri 'self'",
		"form-action 'self'",
	)
	return strings.Join(directives, "; ")
}

// websocketOrigin turns http://host into ws://host and https://host into wss://host.
func websocketOrigin(origin string) string {
	u, err := url.Parse(origin)
	if err != nil {
		return ""
	}
	switch u.Scheme {
	case "http":
		return "ws://" + u.Host
	case "https":
		return "wss://" + u.Host
	}
	return ""
}

// Documents parses every regular HTML file below the root and returns the policy and
// the content hash of each, keyed by its name in the file system. A browser that
// follows a link without a reload adds the styles of the next page under the policy
// of the first one. So the policy of a served document also allows the inline styles
// of all other served documents, when served reports their names and the policy
// stays within MaxPolicy. Scripts and style attributes count only for their own
// document.
func Documents(fsys fs.FS, o Options, served func(name string) bool) (map[string]Document, error) {
	out := map[string]Document{}
	hashes := map[string]Hashes{}
	// The walk is in the order of the names, so the order of the styles is stable.
	var siteStyles []string
	seen := map[string]bool{}
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// A link is not followed here: the server resolves links at start and looks up the policy
		// under the name of the target.
		if !d.Type().IsRegular() || !strings.EqualFold(path.Ext(name), ".html") {
			return nil
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return fmt.Errorf("read %s: %w", name, err)
		}
		h, err := HashInline(bytes.NewReader(data), o.StyleAttributes)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		hashes[name] = h
		sum := sha256.Sum256(data)
		out[name] = Document{ETag: hex.EncodeToString(sum[:12])}
		if !served(name) {
			return nil
		}
		for _, style := range h.Styles {
			if !seen[style] {
				seen[style] = true
				siteStyles = append(siteStyles, style)
			}
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan the site files: %w", err)
	}
	// Every source has the same length, and a space goes before it.
	sourceLen := len(" " + hashSource(nil))
	for name, h := range hashes {
		doc := out[name]
		doc.CSP = Policy(o, h)
		if others := len(siteStyles) - len(h.Styles); served(name) && others > 0 {
			// The length is known without building the policy, which could be very long.
			if len(doc.CSP)+others*sourceLen <= MaxPolicy {
				h.Styles = siteStyles
				doc.CSP = Policy(o, h)
			} else {
				doc.OwnStylesOnly = true
			}
		}
		out[name] = doc
	}
	return out, nil
}
