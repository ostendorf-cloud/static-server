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
	return err == nil && uniqueSubtags(strings.ToLower(tag))
}

// Parse can normalize away repeated variants and extension singletons.
// Check the original spelling, leaving extension values and private use alone.
func uniqueSubtags(tag string) bool {
	primary, rest, _ := strings.Cut(tag, "-")
	if primary == "x" || rest == "" {
		return true
	}
	seen := map[string]bool{}
	inExtension := false
	for part := range strings.SplitSeq(rest, "-") {
		if part == "x" {
			break
		}
		if len(part) == 1 {
			inExtension = true
		} else if inExtension || !isVariant(part) {
			continue
		}
		if seen[part] {
			return false
		}
		seen[part] = true
	}
	return true
}

func isVariant(part string) bool {
	return len(part) >= 5 || (len(part) == 4 && part[0] >= '0' && part[0] <= '9')
}

func (r *reader) languageStarts() ([]LanguageStart, string) {
	const starts, fallback = "LANGUAGE_STARTS", "DEFAULT_LANGUAGE"
	raw, def := r.value(starts, ""), r.value(fallback, "")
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
