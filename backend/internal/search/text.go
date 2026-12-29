package search

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"regexp"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"golang.org/x/text/encoding/charmap"
)

type textPattern struct {
	expression *regexp.Regexp
	literal    []byte
	fold       bool
	words      bool
}

func parseText(m api.TextMatch) (textPattern, error) {
	p := textPattern{words: m.Words}
	if m.Regexp {
		var err error
		p.expression, err = expression(m, m.Words)
		return p, err
	}
	p.fold = !m.MatchCase
	if p.fold {
		m.Pattern = fold(m.Pattern)
	}
	p.literal = []byte(m.Pattern)
	return p, nil
}

const readSize = 128 << 10

type textReader struct {
	*bufio.Reader
	folded []byte
}

var readers = sync.Pool{
	New: func() any { return &textReader{Reader: bufio.NewReaderSize(nil, readSize)} },
}

func (p *textPattern) find(ctx context.Context, file io.Reader) (*api.Match, error) {
	in := readers.Get().(*textReader)
	in.Reset(file)
	defer func() {
		in.Reset(nil)
		if cap(in.folded) > readSize {
			in.folded = nil
		}
		readers.Put(in)
	}()
	head, _ := in.Peek(8192)
	if bytes.IndexByte(head, 0) >= 0 {
		return nil, nil
	}
	var offset int64
	var long []byte
	windows := false
	for line := int64(1); ctx.Err() == nil; line++ {
		part, err := in.ReadSlice('\n')
		if len(part) == 0 && len(long) == 0 && err == io.EOF {
			return nil, nil
		}
		for err == bufio.ErrBufferFull && ctx.Err() == nil {
			long = append(long, part...)
			part, err = in.ReadSlice('\n')
		}
		if err != nil && err != io.EOF {
			return nil, err
		}
		if len(long) != 0 {
			part = append(long, part...)
			long = part[:0]
		}
		data := bytes.TrimSuffix(bytes.TrimSuffix(part, []byte("\n")), []byte("\r"))
		if !windows && !utf8.Valid(data) {
			windows = true
		}
		if windows {
			data, err = charmap.Windows1250.NewDecoder().Bytes(data)
			if err != nil {
				return nil, err
			}
		}
		if at := p.index(ctx, in, data); at >= 0 {
			text := snippet(data, at)
			if windows {
				at = utf8.RuneCount(data[:at])
			}
			return &api.Match{Line: line, Offset: offset + int64(at), Text: text}, nil
		}
		offset += int64(len(part))
		if err == io.EOF {
			break
		}
	}
	return nil, ctx.Err()
}

func (p *textPattern) index(ctx context.Context, in *textReader, line []byte) int {
	if p.expression != nil {
		var match []int
		if len(line) > readSize {
			reader := &lineReader{ctx, bytes.NewReader(line)}
			match = p.expression.FindReaderSubmatchIndex(reader)
		} else {
			match = p.expression.FindSubmatchIndex(line)
		}
		if match == nil {
			return -1
		}
		if p.words {
			return match[2]
		}
		return match[0]
	}
	data := line
	if p.fold {
		in.folded = foldLine(ctx, in.folded[:0], line)
		data = in.folded
	}
	for start := 0; start <= len(data); {
		i := bytes.Index(data[start:], p.literal)
		if i < 0 {
			break
		}
		i += start
		if !p.words || wholeWord(data, i, i+len(p.literal)) {
			if p.fold {
				return originalOffset(line, i)
			}
			return i
		}
		start = i + 1
	}
	return -1
}

func wholeWord(data []byte, start, end int) bool {
	before, _ := utf8.DecodeLastRune(data[:start])
	after, _ := utf8.DecodeRune(data[end:])
	return !word(before) && !word(after)
}

func word(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
}

func snippet(line []byte, at int) string {
	start := at
	for i := 0; i < 70 && start > 0; i++ {
		_, size := utf8.DecodeLastRune(line[:start])
		start -= size
	}
	end := start
	for i := 0; i < 200 && end < len(line); i++ {
		_, size := utf8.DecodeRune(line[end:])
		end += size
	}
	return string(line[start:end])
}

// A regexp on a long line must still be interruptible.
type lineReader struct {
	ctx context.Context
	*bytes.Reader
}

func (r *lineReader) ReadRune() (rune, int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, 0, err
	}
	return r.Reader.ReadRune()
}
