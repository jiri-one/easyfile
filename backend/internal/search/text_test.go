package search

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"golang.org/x/sys/unix"
	"golang.org/x/text/encoding/charmap"
)

func TestText(t *testing.T) {
	root := t.TempDir()
	data := "První\r\nŘeka žlutá ŘEKA\r\nkonec\n"
	write(t, root+"/utf8", data)
	legacy, err := charmap.Windows1250.NewEncoder().String(data)
	if err != nil {
		t.Fatal(err)
	}
	write(t, root+"/legacy", legacy)
	write(t, root+"/binary", "Řeka\x00")
	if err := os.Symlink(root+"/utf8", root+"/link"); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(root+"/pipe", 0600); err != nil {
		t.Fatal(err)
	}

	q := api.Search{Location: api.Location{Path: root}}
	for _, text := range []api.TextMatch{
		{Pattern: "zluta", Words: true},
		{Pattern: "ŽLUTÁ", Words: true},
		{Pattern: "ŽL.*?Á", Regexp: true, Words: true},
		{Pattern: "žlutá", MatchCase: true},
	} {
		q.Text = text
		hits, done := collect(t, &local.FS{}, q)
		if len(hits) != 2 || done.Unreadable != 0 {
			t.Fatalf("%+v: %v, %+v", text, hits, done)
		}
		for _, hit := range hits {
			want := len("První\r\nŘeka ")
			if hit.Entry.Name == "legacy" {
				want = utf8.RuneCountInString("První\r\nŘeka ")
			}
			if hit.Line != 2 || hit.Offset != int64(want) || hit.Text != "Řeka žlutá ŘEKA" {
				t.Fatalf("%+v: %+v", text, hit.Match)
			}
		}
	}

	for _, text := range []api.TextMatch{
		{Pattern: "REKA", Regexp: true},
		{Pattern: "ŽLUTÁ", MatchCase: true},
		{Pattern: "lut", Words: true},
		{Pattern: "lut", Regexp: true, Words: true},
		{Pattern: "první.*řeka", Regexp: true},
	} {
		q.Text = text
		if hits, _ := collect(t, &local.FS{}, q); len(hits) != 0 {
			t.Fatalf("%+v: %v", text, hits)
		}
	}

	q.Text = api.TextMatch{Pattern: "[z-a]", Regexp: true}
	if _, err := Start(t.Context(), &local.FS{}, q); files.CodeOf(err) != files.Invalid ||
		!strings.Contains(err.Error(), "text:") {
		t.Fatalf("invalid expression: %v", err)
	}
}

func TestFirstMatch(t *testing.T) {
	for _, test := range []struct {
		line string
		text api.TextMatch
		at   int
	}{
		{"\n", api.TextMatch{Pattern: "^$", Regexp: true}, 0},
		{"\nend", api.TextMatch{Pattern: "END"}, 1},
		{"Ň\u030c Pe\u0301ta", api.TextMatch{Pattern: "peta"}, len("Ň\u030c ")},
		{"pěšky123 pěšky!", api.TextMatch{Pattern: "pesky", Words: true}, len("pěšky123 ")},
		{"žltýlt lt", api.TextMatch{Pattern: "lt", Words: true, Regexp: true}, len("žltýlt ")},
	} {
		p, err := parseText(test.text)
		if err != nil {
			t.Fatal(err)
		}
		hit, err := p.find(t.Context(), strings.NewReader(test.line))
		if err != nil || hit == nil || hit.Offset != int64(test.at) {
			t.Fatalf("%q: %+v, %v", test.line, hit, err)
		}
	}
}

func TestLongLineAcrossReads(t *testing.T) {
	prefix := bytes.Repeat([]byte("ř"), 8*readSize-2)
	line := append(prefix, []byte("needle"+strings.Repeat("x", 500))...)
	for _, text := range []api.TextMatch{{Pattern: "needle"}, {Pattern: "n.*le", Regexp: true}} {
		p, err := parseText(text)
		if err != nil {
			t.Fatal(err)
		}
		hit, err := p.find(t.Context(), bytes.NewReader(line))
		if err != nil || hit == nil || hit.Offset != int64(len(prefix)) || hit.Line != 1 ||
			!strings.Contains(hit.Text, "needle") || utf8.RuneCountInString(hit.Text) > 200 {
			t.Fatalf("%+v: %+v, %v", text, hit, err)
		}
	}
}

func TestEncodingFromFileHeader(t *testing.T) {
	// The first two Windows-1250 bytes alone also form a valid UTF-8 character.
	p, err := parseText(api.TextMatch{Pattern: "Ă©", MatchCase: true})
	if err != nil {
		t.Fatal(err)
	}
	hit, err := p.find(t.Context(), strings.NewReader("\xc3\xa9\n\xf8"))
	if err != nil || hit == nil || hit.Text != "Ă©" || hit.Offset != 0 {
		t.Fatalf("%+v, %v", hit, err)
	}
	line := strings.Repeat("x", 8191) + "řeka"
	p, err = parseText(api.TextMatch{Pattern: "řeka", MatchCase: true})
	if err != nil {
		t.Fatal(err)
	}
	hit, err = p.find(t.Context(), strings.NewReader(line))
	if err != nil || hit == nil || hit.Offset != 8191 {
		t.Fatalf("%+v, %v", hit, err)
	}
}
