// SPDX-License-Identifier: Apache-2.0

package settings

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/text/language"

	"github.com/ostendorf-cloud/static-server/internal/value"
)

// LanguageStart pairs a lower-case language tag with a site-relative path.
type LanguageStart struct {
	Tag  string
	Path string
}

// Parse accepts some non-BCP 47 spellings such as en_US.
var tagSyntax = regexp.MustCompile(`^[a-zA-Z]{1,8}(-[a-zA-Z0-9]{1,8})*$`)

// ValidLanguage reports whether tag names a concrete language tag.
func ValidLanguage(tag string) bool {
	if !tagSyntax.MatchString(tag) {
		return false
	}
	_, err := language.Parse(tag)
	return err == nil
}

func (r *reader) languageStarts() ([]LanguageStart, string) {
	const starts, fallback = "LANGUAGE_STARTS", "DEFAULT_LANGUAGE"
	raw, def := r.env[Prefix+starts], r.env[Prefix+fallback]
	if raw == "" && def == "" {
		return nil, ""
	}
	if raw == "" || def == "" {
		r.fail(starts, errors.New("set together with STATIC_SERVER_DEFAULT_LANGUAGE"))
		return nil, ""
	}
	var result []LanguageStart
	paths := map[string]string{}
	for pair := range strings.SplitSeq(raw, ",") {
		tag, path, ok := strings.Cut(pair, "=")
		if !ok || tag == "" || path == "" {
			r.fail(starts, errors.New("expected language=path"))
			continue
		}
		if !ValidLanguage(tag) {
			r.fail(starts, fmt.Errorf("invalid language tag %q", tag))
			continue
		}
		tag = strings.ToLower(tag)
		if _, exists := paths[tag]; exists {
			r.fail(starts, fmt.Errorf("duplicate language %q", tag))
			continue
		}
		if _, err := value.ParsePath(path); err != nil || strings.Contains(path, "//") {
			r.fail(starts, fmt.Errorf("expected a plain path below / for %s", tag))
			continue
		}
		paths[tag] = path
		result = append(result, LanguageStart{Tag: tag, Path: path})
	}
	target := paths[strings.ToLower(def)]
	if !ValidLanguage(def) || target == "" {
		r.fail(fallback, errors.New("must name a key in STATIC_SERVER_LANGUAGE_STARTS"))
	}
	slices.SortFunc(result, func(a, b LanguageStart) int { return cmp.Compare(a.Tag, b.Tag) })
	return result, target
}
