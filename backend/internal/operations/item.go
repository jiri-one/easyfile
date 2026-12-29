package operations

import (
	"path"
	"strconv"
	"strings"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type versions struct{ source, output string }

func (t *item) stamps() *versions {
	if t.versions == nil {
		t.versions = &versions{}
	}
	return t.versions
}

type item struct {
	written, attempted, repair, damaged bool
	failed, unproven                    bool
	parent                              *item
	entry                               files.Entry
	paths                               *paths
	existing                            *files.Details
	versions                            *versions
	skip, replace, renamed, complete    bool
	incomplete, resumed, covered, whole bool
}

// Only roots, directories and renamed files need their own paths.
type paths struct {
	source                    api.Location
	place                     files.FS
	relative, target, trashID string
	direct                    bool
	level                     uint16
	inode                     uint64
}

func (t *item) mayExist() bool {
	return t.parent == nil || t.parent.existing != nil && t.parent.existing.Entry.Kind == files.Dir
}

func (t *item) size() int64 {
	if t.entry.Kind == files.File {
		return t.entry.Size
	}
	return 0
}

// Large files take turns, so the small ones overtake them.
func (t *item) large() bool { return t.size() >= 64<<10 }

func join(dir, name string) string {
	if dir == "" || dir == "/" {
		return dir + name
	}
	return dir + "/" + name
}

func (t *item) source() api.Location {
	if t.paths != nil {
		return t.paths.source
	}
	loc := t.parent.paths.source
	if t.parent.paths.place != nil {
		loc.Path = join(loc.Path, t.entry.Name)
	}
	return loc
}

func (t *item) target() string {
	if t.paths != nil {
		return t.paths.target
	}
	return join(t.parent.paths.target, t.entry.Name)
}

func (t *item) relative() string {
	if t.paths != nil {
		return t.paths.relative
	}
	return join(t.parent.paths.relative, t.entry.Name)
}

func (t *item) location() *paths {
	if t.paths != nil {
		return t.paths
	}
	return t.parent.paths
}

func (t *item) place() files.FS { return t.location().place }

func (t *item) setTarget(target string) {
	if t.paths == nil {
		t.paths = &paths{source: t.source(), place: t.place(), relative: t.relative(), direct: t.parent.paths.direct}
	}
	t.paths.target = target
}

type names map[string]int

func (used names) reserve(name string) string {
	candidate := name
	for used[candidate] != 0 {
		used[name]++
		candidate = numbered(name, used[name])
	}
	used[candidate] = 1
	return candidate
}

func extension(name string) string {
	ext := path.Ext(name)
	if prefix := len(name) - len(ext) - 4; prefix > 0 && strings.EqualFold(name[prefix:len(name)-len(ext)], ".tar") {
		switch strings.ToLower(ext) {
		case ".gz", ".zst", ".bz2", ".xz":
			return name[prefix:]
		}
	}
	if ext == name || len(ext) > 100 {
		return ""
	}
	return ext
}

func Numbered(name, candidate string) bool {
	stem, ok := strings.CutSuffix(candidate, ")"+extension(name))
	i := strings.LastIndex(stem, " (")
	if !ok || i < 0 {
		return false
	}
	n, err := strconv.Atoi(stem[i+2:])
	return err == nil && n >= 2 && validName(name) && numbered(name, n) == candidate
}

func numbered(name string, i int) string {
	ext := extension(name)
	base := local.Decode(strings.TrimSuffix(name, ext))
	suffix := " (" + strconv.Itoa(i) + ")" + local.Decode(ext)
	return local.Encode(base[:min(len(base), 255-len(suffix))] + suffix)
}
