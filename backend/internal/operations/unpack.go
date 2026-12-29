package operations

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"golang.org/x/sys/unix"
)

type memberKey struct {
	parent *item
	name   string
}

type extraction struct {
	*plan
	source      api.Location
	index       map[memberKey]*item
	root        *os.Root
	folderBytes int
}

func canUnpack(name string) bool { return isZip(name) || tarball(name) != nil }

func unpack(ctx context.Context, resolver Resolver, spec api.JobSpec, control Control, options Options) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	source := spec.Sources[0]
	input, err := resolver.Resolve(ctx, source)
	if err != nil {
		return err
	}
	info, err := input.Stat(ctx, source.Path)
	if err != nil {
		return err
	}
	if info.Entry.Kind != files.File {
		return invalid(source.Path)
	}
	archive := archiveSource{ctx: ctx, place: input, name: source.Path, size: info.Entry.Size, control: control}
	dest, err := resolver.Resolve(ctx, *spec.Dest)
	if err != nil {
		return err
	}
	x := &extraction{
		plan:   &plan{ctx: ctx, control: control, spec: spec, dest: dest, options: options},
		source: source, index: make(map[memberKey]*item),
	}
	dir, err := dest.Stat(ctx, spec.Dest.Path)
	if err := x.destination(spec.Dest.Path, dir, err); err != nil {
		return err
	}
	if err := x.parents(orLocal(source.FS), &sourceGroup{place: input, paths: []string{source.Path}}, []files.StatResult{{Details: info}}); err != nil {
		return err
	}
	if _, ok := dest.(*local.FS); ok {
		x.root, err = os.OpenRoot(local.Decode(spec.Dest.Path))
		if err != nil {
			return files.Wrap(spec.Dest.Path, err)
		}
		defer x.root.Close()
	}
	if err := archive.walk(true, x.inspect); err != nil {
		return err
	}
	if err := x.restoreCheckpoint(); err != nil {
		return err
	}
	answer, err := control.Plan(int64(len(x.items)), x.bytes, x.conflicts)
	if err != nil {
		return err
	}
	if err = x.decide(answer); err != nil {
		return err
	}
	defer x.closeDisks()
	if err := x.openDisks(); err != nil {
		return err
	}
	now, err := input.Stat(ctx, source.Path)
	if err != nil {
		return err
	}
	if !sameEntry(info.Entry, now.Entry) || info.Inode != now.Inode {
		return changed(source.Path)
	}
	stop := x.watch(cancel)
	defer stop()
	for _, task := range x.items {
		if err := control.Check(); err != nil {
			return err
		}
		if task.parent != nil && task.parent.skip {
			task.skip = true
		}
		if task.skip {
			x.recordWrite(task, nil)
			control.Advance(task.target(), 1, task.size())
			continue
		}
		if task.entry.Kind != files.Dir {
			continue
		}
		if err := x.atParent(task, x.directory); err != nil {
			x.problem(task, err, true)
			task.skip = true
		}
		control.Advance(task.target(), 1, 0)
	}
	if err := archive.walk(false, x.extract); err != nil {
		if cause := context.Cause(ctx); cause != nil {
			return cause
		}
		return err
	}
	for i := len(x.items) - 1; i >= 0; i-- {
		task := x.items[i]
		_, merged := options.Folders[task.target()]
		if task.skip || task.entry.Kind != files.Dir || task.existing != nil && (!options.Resume || merged) {
			continue
		}
		if err := x.atParent(task, x.setDirectory); err != nil {
			x.problem(task, err, false)
		}
	}
	stop()
	if err := context.Cause(ctx); err != nil {
		return err
	}
	return x.finishWrites()
}

func archivePath(name string) string {
	return strings.TrimSuffix(strings.TrimPrefix(name, "./"), "/")
}

func (x *extraction) inspect(name string, entry files.Entry, _ io.Reader) error {
	name = archivePath(name)
	if !x.options.Retry.member(x.source, name) || name == "." && entry.Kind == files.Dir {
		return nil
	}
	if len(local.Decode(name)) > 4096 {
		return invalid(name)
	}
	if !fs.ValidPath(name) || name == "." || entry.Size < 0 || !local.ValidPath("/"+name) {
		x.control.Problem(Failure{Location: x.source, Member: name}, invalid(name))
		return nil
	}
	if entry.Kind == files.Other {
		x.control.Problem(Failure{Location: x.source, Member: name}, unsupported(name))
		return nil
	}
	var parent *item
	parts := strings.Split(name, "/")
	if len(parts) > 1024 {
		return invalid(name)
	}
	prefix := 0
	for i, part := range parts {
		prefix += len(part) + 1
		key := memberKey{parent, part}
		last := i == len(parts)-1
		if old, ok := x.index[key]; ok {
			if old.entry.Kind != files.Dir || last && entry.Kind != files.Dir {
				x.control.Problem(Failure{Location: x.source, Member: name}, invalid(name))
				return nil
			}
			if last {
				old.entry = entry
			}
			parent = old
			continue
		}
		child := files.Entry{Name: part, Kind: files.Dir, Mode: 0755}
		if last {
			child = entry
		}
		if child.Kind == files.Dir {
			x.folderBytes += 2*prefix + len(x.spec.Dest.Path)
			if x.folderBytes > windowLimit {
				return invalid(name)
			}
		}
		child.Name = strings.Clone(part)
		task := &item{entry: child, parent: parent}
		if parent == nil {
			task.paths = &paths{source: x.source, relative: child.Name, target: join(x.spec.Dest.Path, child.Name)}
		} else if child.Kind == files.Dir {
			task.setTarget(task.target())
		}
		if err := x.inspectTarget(task, nil); err != nil {
			return err
		}
		if task.size() > math.MaxInt64-x.bytes {
			return invalid(name)
		}
		x.bytes += task.size()
		x.items = append(x.items, task)
		x.index[memberKey{parent, child.Name}] = task
		parent = task
	}
	return nil
}

// Keep the parent open so a concurrent rename cannot redirect a write outside the extraction root.
func (x *extraction) atParent(task *item, run func(*item) error) error {
	if x.root == nil {
		return run(task)
	}
	rel, err := filepath.Rel(local.Decode(x.spec.Dest.Path), local.Decode(task.target()))
	if err != nil {
		return err
	}
	dir, err := x.root.OpenFile(path.Dir(rel), unix.O_DIRECTORY|unix.O_PATH|unix.O_NOFOLLOW, 0)
	if err != nil {
		return files.Wrap(task.target(), err)
	}
	defer dir.Close()
	pinned := *task
	dirPath := "/proc/self/fd/" + strconv.Itoa(int(dir.Fd()))
	pinned.paths = &paths{target: dirPath + "/" + local.Encode(path.Base(rel))}
	err = run(&pinned)
	if coded, ok := errors.AsType[*files.Error](err); ok {
		return &files.Error{Code: coded.Code, Path: task.target(), Err: coded.Err}
	}
	return files.Wrap(task.target(), err)
}

func (x *extraction) extract(name string, entry files.Entry, in io.Reader) error {
	var task *item
	for part := range strings.SplitSeq(archivePath(name), "/") {
		task = x.index[memberKey{task, part}]
		if task == nil {
			return nil
		}
	}
	if task == nil || task.skip || task.entry.Kind == files.Dir || task.complete {
		return nil
	}
	if entry.Kind == files.Other {
		err := unsupported(name)
		x.problem(task, err, false)
		x.recordWrite(task, err)
		return nil
	}
	if entry != task.entry {
		return changed(name)
	}
	if sameFS(x.source, *x.spec.Dest) && x.source.Path == task.target() {
		return invalid(task.target())
	}
	err := x.atParent(task, func(file *item) error {
		if err := x.checkTarget(file); err != nil {
			return err
		}
		if file.entry.Kind == files.Link {
			return x.writeLink(file)
		}
		mode := entry.Mode & 0777
		options := files.PutOptions{
			Attributes: files.Attributes{Mode: &mode, Modified: &entry.Modified},
			Size:       entry.Size, Replace: file.replace, Stage: x.stage(task.target()), Sync: perFileSync(x.dest, file.replace),
		}
		reader := &memberReader{input: in, control: x.control, name: task.target()}
		return x.dest.Put(x.writeContext(file), file.target(), reader, options)
	})
	if err != nil {
		if files.CodeOf(err) == files.NoSpace || x.ctx.Err() != nil {
			return err
		}
		x.problem(task, files.Wrap(task.target(), err), false)
	} else {
		task.complete = true
		x.control.Advance(task.target(), 1, 0)
	}
	x.recordWrite(task, err)
	return nil
}

func (x *extraction) setDirectory(task *item) error {
	mode := task.entry.Mode & 0777
	attrs := files.Attributes{Mode: &mode}
	if task.entry.Modified != 0 {
		attrs.Modified = &task.entry.Modified
	}
	return local.MetadataError(x.dest.SetAttributes(x.ctx, task.target(), attrs))
}

type memberReader struct {
	input   io.Reader
	control Control
	name    string
}

func (r *memberReader) Read(buf []byte) (int, error) {
	if err := r.control.Check(); err != nil {
		return 0, err
	}
	n, err := r.input.Read(buf)
	r.control.Advance(r.name, 0, int64(n))
	return n, err
}
