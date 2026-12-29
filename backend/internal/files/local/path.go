package local

import (
	"strings"
	"unicode/utf8"

	"github.com/jiri-one/easyfile/backend/internal/files"
)

const escape = 0x10ff00

// The unused zero-byte escape quotes a literal code point in the escape range.
func Encode(s string) string {
	if utf8.ValidString(s) && !strings.Contains(s, "\xf4\x8f") {
		return s
	}
	var b strings.Builder
	for len(s) > 0 {
		r, n := utf8.DecodeRuneInString(s)
		if r == utf8.RuneError && n == 1 {
			b.WriteRune(escape + rune(s[0]))
		} else {
			if r >= escape {
				b.WriteRune(escape)
			}
			b.WriteRune(r)
		}
		s = s[n:]
	}
	return b.String()
}

func Decode(s string) string {
	if !strings.Contains(s, "\xf4\x8f") {
		return s
	}
	var b strings.Builder
	quoted := false
	for _, r := range s {
		switch {
		case quoted:
			b.WriteRune(r)
			quoted = false
		case r == escape:
			quoted = true
		case r >= escape+128:
			b.WriteByte(byte(r - escape))
		default:
			b.WriteRune(r)
		}
	}
	if quoted {
		b.WriteRune(escape)
	}
	return b.String()
}

func ValidPath(s string) bool {
	if !strings.HasPrefix(s, "/") || strings.ContainsRune(s, 0) || !utf8.ValidString(s) {
		return false
	}
	if strings.Contains(s, "\xf4\x8f") && Encode(Decode(s)) != s {
		return false
	}
	for part := range strings.SplitSeq(s, "/") {
		if part == ".." {
			return false
		}
	}
	return true
}

func check(path string) error {
	if !ValidPath(path) {
		return &files.Error{Code: files.Invalid, Path: path}
	}
	return nil
}
