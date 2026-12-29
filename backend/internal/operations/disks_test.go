package operations

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
)

type busyMachine struct {
	*mergedDisk
	free, held int
}

type heldDisk struct{ machine *busyMachine }

func (d heldDisk) Flush(context.Context) error { return nil }
func (d heldDisk) Close() error {
	d.machine.held--
	return nil
}

func (m *busyMachine) OpenDisk(context.Context, string) (files.Disk, error) {
	if m.held == m.free {
		return nil, &files.Error{Code: files.Offline}
	}
	m.held++
	return heldDisk{m}, nil
}

type patientRun struct {
	*testRun
	wait func()
}

func (r patientRun) Wait(error, time.Duration) error {
	r.wait()
	return nil
}

func TestWaitingJobHoldsNoDisks(t *testing.T) {
	src, dst := t.TempDir()+"/tree", t.TempDir()
	must(t, os.Mkdir(src, 0700))
	must(t, os.WriteFile(src+"/item", nil, 0600))
	must(t, os.Mkdir(dst+"/tree", 0700))
	m := &busyMachine{mergedDisk: &mergedDisk{FS: &local.FS{}, root: dst + "/tree"}, free: 1}
	waits := 0
	run := patientRun{&testRun{disk: &local.FS{}, other: m}, func() {
		waits++
		if m.held != 0 {
			t.Error("a waiting job holds a disk")
		}
		m.free = 2
	}}
	spec := job(api.Copy, dst, src)
	spec.Dest.FS = "other"
	_, err := Run(t.Context(), run, spec, run, Options{})
	must(t, err)
	if waits != 1 || m.held != 0 || len(run.errors) > 0 {
		t.Fatal(waits, m.held, run.errors)
	}
}

func TestTooManyDisksOnOneMachine(t *testing.T) {
	spec := job(api.Copy, "/", "/file")
	p := &plan{ctx: t.Context(), control: &testRun{}, spec: spec, dest: &remote.Client{}, lowSpace: true}
	p.items = []*item{{entry: files.Entry{Kind: files.File, Name: "file"}, paths: &paths{}}}
	for i := range remote.DiskLimit + 1 {
		p.rememberDisk("/disk"+strconv.Itoa(i), uint64(i))
	}
	if err := p.openDisks(); files.CodeOf(err) != files.Invalid {
		t.Fatal(err)
	}
}
