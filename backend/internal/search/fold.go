package search

import (
	"context"
	"unicode/utf8"
)

var latin = func() [512]rune {
	var table [512]rune
	for i := range table {
		table[i] = foldRune(rune(i))
	}
	return table
}()

func foldLine(ctx context.Context, out, line []byte) []byte {
	for i := 0; i < len(line); {
		if i&0xffff == 0 && ctx.Err() != nil {
			return nil
		}
		c := line[i]
		if c < utf8.RuneSelf {
			out = append(out, byte(latin[c]))
			i++
			continue
		}
		r, n := utf8.DecodeRune(line[i:])
		i += n
		if r < rune(len(latin)) {
			r = latin[r]
		} else {
			r = foldRune(r)
		}
		if r >= 0 {
			out = utf8.AppendRune(out, r)
		}
	}
	return out
}

// Only a matching line needs a second pass to recover the original byte offset.
func originalOffset(line []byte, at int) int {
	for i := 0; i < len(line); {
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
