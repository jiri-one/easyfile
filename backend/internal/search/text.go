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

const (
	readSize = 128 << 10
	// A longer line is searched in overlapping pieces, as if each were a line.
	longLine = 1 << 20
	overlap  = 8 << 10
)

type textReader struct {
	*bufio.Reader
	folded []byte
	long   []byte
	// Where the next piece of a long line starts in long, 0 outside of one.
	next int
}

var readers = sync.Pool{
	New: func() any { return &textReader{Reader: bufio.NewReaderSize(nil, readSize)} },
}

func (p *textPattern) find(ctx context.Context, file io.Reader) (*api.Match, error) {
	in := readers.Get().(*textReader)
	in.Reset(file)
	defer func() {
		in.Reset(nil)
		in.long, in.next = nil, 0
		if cap(in.folded) > readSize {
			in.folded = nil
		}
		readers.Put(in)
	}()
	head, err := in.Peek(8192)
	if err != nil && err != io.EOF {
		return nil, err
	}
	if bytes.IndexByte(head, 0) >= 0 {
		return nil, nil
	}
	if err == nil {
		head = completeRunes(head)
	}
	windows := !utf8.Valid(head)
	var offset int64
	line := int64(1)
	for ctx.Err() == nil {
		part, advance, err := in.piece(ctx)
		if err != nil && err != io.EOF {
			return nil, err
		}
		if len(part) == 0 {
			break
		}
		data := bytes.TrimSuffix(bytes.TrimSuffix(part, []byte("\n")), []byte("\r"))
		if !windows && offset+int64(len(data)) > int64(len(head)) && !utf8.Valid(data) {
			windows = true
		}
		if windows {
			decoded, decodeErr := charmap.Windows1250.NewDecoder().Bytes(data)
			if decodeErr != nil {
				return nil, decodeErr
			}
			data = decoded
		}
		if at := p.index(ctx, in, data); at >= 0 {
			text := snippet(data, at)
			if windows {
				at = utf8.RuneCount(data[:at])
			}
			return &api.Match{Line: line, Offset: offset + int64(at), Text: text}, nil
		}
		if err == io.EOF {
			break
		}
		offset += int64(advance)
		if part[len(part)-1] == '\n' {
			line++
		}
	}
	return nil, ctx.Err()
}

// The sample can end in the middle of a UTF-8 character.
func completeRunes(head []byte) []byte {
	last := len(head) - 1
	for last > 0 && !utf8.RuneStart(head[last]) {
		last--
	}
	if !utf8.FullRune(head[last:]) {
		return head[:last]
	}
	return head
}

// piece returns the next line or the next piece of a long one, and how far the
// one after it starts.
func (in *textReader) piece(ctx context.Context) (part []byte, advance int, err error) {
	if in.next == 0 {
		part, err = in.ReadSlice('\n')
		if err != bufio.ErrBufferFull {
			return part, len(part), err
		}
		in.long = append(in.long[:0], part...)
	} else {
		in.long = append(in.long[:0], in.long[in.next:]...)
		in.next = 0
	}
	for len(in.long) < longLine {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		part, err = in.ReadSlice('\n')
		in.long = append(in.long, part...)
		if err != bufio.ErrBufferFull {
			return in.long, len(in.long), err
		}
	}
	in.next = len(in.long) - overlap
	for in.next < len(in.long) && !utf8.RuneStart(in.long[in.next]) {
		in.next++
	}
	return completeRunes(in.long), in.next, nil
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
	for start := 0; start <= len(data) && ctx.Err() == nil; {
		i := bytes.Index(data[start:], p.literal)
		if i < 0 {
			break
		}
		i += start
		if !p.words || wholeWord(data, i, i+len(p.literal)) {
			if p.fold {
				return originalOffset(ctx, line, i)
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
