// SPDX-License-Identifier: Apache-2.0

package serve

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/ostendorf-cloud/static-server/internal/settings"
)

type preference struct {
	tag    string
	weight float64
}

// Bound the number of subtag lookups per header entry.
const maxLanguageTagBytes = 255

var languageEntry = regexp.MustCompile(`^[ \t]*([A-Za-z0-9-]+)[ \t]*(?:;[ \t]*[qQ]=(0(?:\.[0-9]{0,3})?|1(?:\.0{0,3})?))?[ \t]*$`)

func preferences(fields []string) []preference {
	var prefs []preference
	for _, field := range fields {
		for entry := range strings.SplitSeq(field, ",") {
			m := languageEntry.FindStringSubmatch(entry)
			if m == nil || len(m[1]) > maxLanguageTagBytes || !settings.ValidLanguage(m[1]) {
				continue
			}
			q := 1.0
			if m[2] != "" {
				q, _ = strconv.ParseFloat(m[2], 64)
			}
			prefs = append(prefs, preference{strings.ToLower(m[1]), q})
		}
	}
	slices.SortStableFunc(prefs, func(a, b preference) int { return cmp.Compare(b.weight, a.weight) })
	return prefs
}

func covers(tag, prefix string) bool {
	return tag == prefix || strings.HasPrefix(tag, prefix+"-")
}

func (o Options) languageStart(fields []string) string {
	prefs := preferences(fields)
	// A more specific range owns its variants even at a lower or zero weight.
	owners := make([]preference, len(o.LanguageStarts))
	for i, start := range o.LanguageStarts {
		for _, p := range prefs {
			if len(p.tag) > len(owners[i].tag) && covers(start.Tag, p.tag) {
				owners[i] = p
			}
		}
	}
	for _, p := range prefs {
		if p.weight == 0 {
			break
		}
		for tag := p.tag; tag != ""; tag = parentTag(tag) {
			variant := ""
			for i, start := range o.LanguageStarts {
				if owner := owners[i]; owner.tag != "" && (owner.weight < p.weight || len(owner.tag) > len(tag)) {
					continue
				}
				if start.Tag == tag {
					return start.Path
				}
				if variant == "" && covers(start.Tag, tag) {
					variant = start.Path
				}
			}
			if variant != "" {
				return variant
			}
		}
	}
	return o.DefaultStart
}

// Drop a trailing extension singleton along with its last subtag.
func parentTag(tag string) string {
	i := strings.LastIndexByte(tag, '-')
	if i < 0 {
		return ""
	}
	if i >= 2 && tag[i-2] == '-' {
		return tag[:i-2]
	}
	return tag[:i]
}
