package local

import (
	"os"
	"testing"
)

func TestTrimOnlyAnIdlePartial(t *testing.T) {
	name := t.TempDir() + "/file"
	p, err := partName(name, "abc")
	must(t, err)
	must(t, os.WriteFile(p, []byte("goodbad"), 0600))
	d := new(FS)
	f, err := os.Open(p)
	must(t, err)
	active, err := lockPart(f)
	must(t, err)
	err = d.TrimPartial(t.Context(), name, "abc", 4)
	active.unlock()
	must(t, f.Close())
	if err == nil {
		t.Fatal("truncated active writer")
	}
	if d.TrimPartial(t.Context(), name, "abc", 8) == nil {
		t.Fatal("extended a short part")
	}
	must(t, d.TrimPartial(t.Context(), name, "abc", 4))
	got, err := os.ReadFile(p)
	must(t, err)
	if string(got) != "good" {
		t.Fatal(string(got))
	}
}
