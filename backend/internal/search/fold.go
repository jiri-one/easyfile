package search

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

var latin = func() [512]rune {
	var table [512]rune
	for i := range table {
		table[i] = baseLetter(rune(i))
	}
	return table
}()

func fold(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return strings.Map(foldRune, s)
		}
	}
	return strings.ToLower(s)
}

func foldRune(r rune) rune {
	if r < rune(len(latin)) {
		return latin[r]
	}
	return baseLetter(r)
}

func baseLetter(r rune) rune {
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

func foldLine(ctx context.Context, out, line []byte) []byte {
	if cap(out) < len(line) {
		out = make([]byte, 0, len(line))
	}
	for i, check := 0, readSize; i < len(line); {
		if i >= check {
			if ctx.Err() != nil {
				return nil
			}
			check += readSize
		}
		c := line[i]
		if c < utf8.RuneSelf {
			out = append(out, byte(latin[c]))
			i++
			continue
		}
		r, n := utf8.DecodeRune(line[i:])
		i += n
		if folded := foldRune(r); folded >= 0 {
			out = utf8.AppendRune(out, folded)
		}
	}
	return out
}

// Only a matching line needs a second pass to recover the original byte offset.
func originalOffset(ctx context.Context, line []byte, at int) int {
	for i := 0; i < len(line); {
		if ctx.Err() != nil {
			return -1
		}
		r, n := utf8.DecodeRune(line[i:])
		if folded := foldRune(r); folded >= 0 {
			if at == 0 {
				return i
			}
			at -= utf8.RuneLen(folded)
		}
		i += n
	}
	return len(line)
}
