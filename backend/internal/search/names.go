package search

import (
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
)

type pattern func(string) bool

type names struct {
	include, exclude []pattern
	expression       *regexp.Regexp
	matchCase        bool
}

func parseNames(m api.TextMatch) (names, error) {
	var n names
	if m.Regexp {
		var err error
		n.expression, err = expression(m, false)
		return n, err
	}
	n.matchCase = m.MatchCase
	var word strings.Builder
	group := &n.include
	add := func() {
		if word.Len() == 0 {
			return
		}
		pattern := word.String()
		if !m.MatchCase {
			pattern = fold(pattern)
		}
		*group = append(*group, namePattern(pattern))
		word.Reset()
	}
	quoted := false
	for _, r := range m.Pattern {
		switch {
		case r == '"':
			quoted = !quoted
		case quoted:
			word.WriteRune(r)
		case r == '|':
			add()
			group = &n.exclude
		case unicode.IsSpace(r):
			add()
		default:
			word.WriteRune(r)
		}
	}
	if quoted {
		return n, fmt.Errorf("missing closing quote")
	}
	add()
	return n, nil
}

func expression(m api.TextMatch, words bool) (*regexp.Regexp, error) {
	pattern := m.Pattern
	if !m.MatchCase {
		pattern = "(?i)" + pattern
	}
	if words {
		// RE2's \b treats accented letters as punctuation.
		const boundary = "[^\\pL\\pN\\pM_]"
		pattern = "(?:^|" + boundary + ")(" + pattern + ")(?:$|" + boundary + ")"
	}
	return regexp.Compile(pattern)
}

func (n *names) check(name string) (match, excluded bool) {
	if n.expression != nil {
		return n.expression.MatchString(name), false
	}
	if len(n.include)+len(n.exclude) == 0 {
		return true, false
	}
	if !n.matchCase {
		name = fold(name)
	}
	if anyPattern(n.exclude, name) {
		return false, true
	}
	return len(n.include) == 0 || anyPattern(n.include, name), false
}

func namePattern(p string) pattern {
	if strings.ContainsRune(p, '?') {
		p = strings.ReplaceAll(p, "\\", "\\\\")
		p = strings.ReplaceAll(p, "[", "\\[")
		return func(name string) bool {
			match, _ := path.Match(p, name)
			return match
		}
	}
	parts := strings.Split(p, "*")
	if len(parts) == 1 {
		return func(name string) bool { return strings.Contains(name, p) }
	}
	return func(name string) bool {
		name, ok := strings.CutPrefix(name, parts[0])
		if !ok {
			return false
		}
		name, ok = strings.CutSuffix(name, parts[len(parts)-1])
		if !ok {
			return false
		}
		for _, part := range parts[1 : len(parts)-1] {
			_, name, ok = strings.Cut(name, part)
			if !ok {
				return false
			}
		}
		return true
	}
}

func anyPattern(patterns []pattern, name string) bool {
	for _, match := range patterns {
		if match(name) {
			return true
		}
	}
	return false
}

func (s *scan) selectName(name string, kind files.Kind) (match, descend bool) {
	q := &s.query
	if !q.Hidden && strings.HasPrefix(name, ".") {
		return false, false
	}
	match, excluded := s.names.check(name)
	if excluded {
		return false, false
	}
	descend = q.Subfolders && kind == files.Dir
	if !match || q.Kind != "" && q.Kind != kind {
		return false, descend
	}
	if kind != files.File {
		return !s.onlyFiles, descend
	}
	if len(s.extensions) != 0 {
		dot := strings.LastIndexByte(name, '.')
		return dot > 0 && s.extensions[strings.ToLower(name[dot+1:])], false
	}
	return true, false
}

func within(value int64, limits api.Limits) bool {
	return (limits.Min == 0 || value >= limits.Min) && (limits.Max == 0 || value <= limits.Max)
}
