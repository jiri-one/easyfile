package search

import (
	"fmt"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"golang.org/x/text/unicode/norm"
)

type names struct {
	include, exclude []string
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
		if strings.ContainsAny(pattern, "*?") {
			pattern = strings.ReplaceAll(pattern, "\\", "\\\\")
			pattern = strings.ReplaceAll(pattern, "[", "\\[")
		}
		*group = append(*group, pattern)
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

func anyPattern(patterns []string, name string) bool {
	for _, p := range patterns {
		if !strings.ContainsAny(p, "*?") {
			if strings.Contains(name, p) {
				return true
			}
		} else if ok, _ := path.Match(p, name); ok {
			return true
		}
	}
	return false
}

func fold(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return strings.Map(foldRune, s)
		}
	}
	return strings.ToLower(s)
}

func foldRune(r rune) rune {
	if r >= utf8.RuneSelf {
		if unicode.IsMark(r) {
			return -1
		}
		if d := norm.NFD.PropertiesString(string(r)).Decomposition(); len(d) != 0 {
			r, _ = utf8.DecodeRune(d)
		}
	}
	return unicode.ToLower(r)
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
