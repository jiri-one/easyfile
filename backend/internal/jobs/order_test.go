package jobs

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/config"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
	"github.com/jiri-one/easyfile/backend/internal/operations"
	"golang.org/x/sys/unix"
)

type machines map[string]string

func (p machines) Peer(id string) (api.Peer, bool) {
	key, ok := p[id]
	return api.Peer{Key: key}, ok
}

func (p machines) Keys() map[string]string { return p }

func orderSpec(kind api.JobKind, source, dest string) api.JobSpec {
	r := api.JobSpec{Kind: kind, Sources: []api.Location{{Path: source}}}
	if dest != "" {
		r.Dest = &api.Location{Path: dest}
	}
	return r
}

func TestJobPairs(t *testing.T) {
	job := func(k api.JobKind, src, dst string) record { return record{Spec: orderSpec(k, src, dst)} }
	remove := func(p string) record { return job(api.Delete, p, "") }
	copyA := job(api.Copy, "/a", "/out")
	move := job(api.Move, "/a/x", "/out")
	named := job(api.Copy, "/b", "/out")
	named.Spec.Name = "new"
	numbered := job(api.Copy, "/one/a", "/out")
	numbered.Spec.Sources = append(numbered.Spec.Sources, api.Location{Path: "/two/a"})
	keepBoth := job(api.Copy, "/b", "/out")
	keepBoth.Names = map[string]string{"b": "B (2)", "dir/c": "c (2)"}
	sync := record{Spec: syncSpec("/from", "/to", "dir/a")}
	undo := job(api.Move, "/out/a", "")
	undo.Undo = &operations.Undo{Kind: "move", Steps: []operations.Step{{Original: api.Location{Path: "/a"}}}}
	undoCopy := job(api.Trash, "/out/a", "")
	undoCopy.Undo = &operations.Undo{Kind: "copy", Steps: undo.Undo.Steps}
	remoteUndo := record{Undo: &operations.Undo{Kind: "copy"}, Remote: &mirror{Machine: "nas"}}
	mapped := job(api.Move, "/srv/x", "/out")
	mapped.Spec.Sources[0].FS = "nas"
	mapped.Aliases = Aliases{Sources: []api.Location{{Path: "/mount/x"}}, Dest: &api.Location{Path: "/other"}}
	second := remove("/srv")
	second.Spec.Sources[0].FS = "two"
	unpack := job(api.Unpack, "/a.zip", "/out")
	const parallel, end, clean = 0, 1, 2
	for _, tc := range []struct {
		name        string
		first, next record
		want        int
	}{
		{"same name", copyA, copyA, end},
		{"read twice", copyA, job(api.Copy, "/a", "/else"), parallel},
		{"same folder", copyA, job(api.Copy, "/b", "/out"), parallel},
		{"common source", copyA, remove("/a"), clean},
		{"folder", move, remove("/a"), clean},
		{"inside", copyA, job(api.Trash, "/a/x", ""), clean},
		{"beside", move, remove("/a/y"), parallel},
		{"prefix", copyA, remove("/ab"), parallel},
		{"read moved source", move, copyA, end},
		{"read target", move, job(api.Copy, "/out", "/else"), end},
		{"take target", move, remove("/out/x"), end},
		{"write taken", remove("/a"), job(api.Copy, "/x", "/a"), end},
		{"write while reading", copyA, job(api.Copy, "/x", "/a"), parallel},
		{"read while writing", job(api.Copy, "/x", "/a"), copyA, end},
		{"another move", copyA, move, end},
		{"renamed", named, remove("/out/new"), end},
		{"old name", named, remove("/out/b"), parallel},
		{"numbered", numbered, remove("/out/a (2)"), end},
		{"keep both", keepBoth, remove("/out/b (2)"), end},
		{"keep both below", keepBoth, remove("/out/c (2)"), parallel},
		{"another case", move, remove("/A"), clean},
		{"another case of target", move, remove("/Out/X"), end},
		{"another case of a Greek letter", job(api.Copy, "/ς", "/out"), remove("/Σ"), clean},
		{"another form of an accent", job(api.Copy, "/\u00e9", "/out"), remove("/E\u0301"), clean},
		{"another form of a Turkish letter", job(api.Copy, "/\u0130", "/out"), remove("/I\u0307"), clean},
		{"sync path", sync, remove("/to/dir"), end},
		{"sync basename", sync, remove("/to/a"), parallel},
		{"sync source", sync, remove("/from"), clean},
		{"archive", job(api.Pack, "/a", "/b.zip"), remove("/b.zip"), end},
		{"extract", unpack, remove("/out/x"), end},
		{"extract twice", unpack, unpack, parallel},
		{"extract source", unpack, remove("/a.zip"), clean},
		{"undo source", undo, remove("/out"), clean},
		{"undo target", undo, remove("/a"), end},
		{"undo copy leaves original alone", undoCopy, remove("/a"), parallel},
		{"undo copy takes output", undoCopy, remove("/out/a"), clean},
		{"undo after copy", copyA, undo, end},
		{"unknown undo here", remoteUndo, remove("/x"), parallel},
		{"unknown undo there", remoteUndo, second, clean},
		{"unknown undo ignored", remoteUndo, move, parallel},
		{"two connections", mapped, second, clean},
		{"different machines", mapped, remove("/srv"), parallel},
		{"mounted", mapped, remove("/mount"), clean},
		{"mounted first", remove("/mount"), mapped, end},
		{"mounted target", mapped, remove("/other/x"), end},
		{"another owner", copyA, remove("/a"), clean},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.first.Job = api.Job{ID: "first", Started: 1}
			tc.first.Owner = "device"
			m := Manager{peers: machines{"nas": "key", "two": "key"}, jobs: map[string]*task{"first": {record: tc.first}}}
			m.order(&tc.next)
			got := parallel
			if dep, ok := tc.next.Behind["first"]; ok {
				got = end
				if dep.Clean {
					got = clean
				}
			}
			if got != tc.want {
				t.Errorf("got %d, want %d", got, tc.want)
			}
		})
	}
}

func startOrder(t *testing.T, m *Manager, owner string, spec api.JobSpec) string {
	t.Helper()
	j, err := m.Start(owner, spec)
	check(t, err)
	return j.ID
}

func unfinished(t *testing.T, m *Manager, id string) {
	t.Helper()
	j := wait(t, m, id, api.Failed)
	if len(j.Errors) != 1 || j.Errors[0].Code != files.Unfinished {
		t.Fatal(j)
	}
}

func TestMoveThenRemove(t *testing.T) {
	for _, choice := range []api.Resolution{api.Overwrite, api.Skip, api.Newer, "cancel", "restart", "error"} {
		t.Run(string(choice), func(t *testing.T) {
			src, dest, state := t.TempDir(), t.TempDir(), t.TempDir()
			check(t, os.WriteFile(src+"/data", []byte("original"), 0600))
			check(t, os.WriteFile(dest+"/data", []byte("old"), 0600))
			check(t, os.Chtimes(src+"/data", time.Time{}, time.Unix(1, 0)))
			m := manager(t, state)
			move := orderSpec(api.Move, src+"/data", dest)
			if choice == "error" {
				move.Sources = append(move.Sources, api.Location{Path: src + "/missing"})
			}
			first := startOrder(t, m, "", move)
			wait(t, m, first, api.Asking)
			next := startOrder(t, m, "", orderSpec(api.Delete, src, ""))
			wait(t, m, next, api.Waiting)
			if choice == "restart" {
				check(t, m.Action("", next, "pause", api.Answer{}))
				m.Close()
				m = manager(t, state)
				m.Restart()
				wait(t, m, first, api.Asking)
				wait(t, m, next, api.Paused)
				check(t, m.Action("", next, "resume", api.Answer{}))
				wait(t, m, next, api.Waiting)
				choice = api.Overwrite
			}
			if choice == "cancel" {
				check(t, m.Action("", first, "cancel", api.Answer{}))
				wait(t, m, first, api.Cancelled)
			} else {
				answer := choice
				if choice == "error" {
					answer = api.Overwrite
				}
				check(t, m.Action("", first, "answer", api.Answer{Conflicts: answer}))
				j := wait(t, m, first, api.Done)
				if j.Skipped != (choice == api.Skip || choice == api.Newer) {
					t.Fatal(j)
				}
			}
			if choice == api.Overwrite {
				wait(t, m, next, api.Done)
				if _, err := os.Stat(src); !os.IsNotExist(err) || read(dest+"/data") != "original" {
					t.Fatal("move and removal did not finish")
				}
			} else {
				unfinished(t, m, next)
				_, err := os.Stat(src)
				check(t, err)
				if choice != "error" {
					if read(src+"/data") != "original" {
						t.Fatal("lost original")
					}
					wait(t, m, startOrder(t, m, "", orderSpec(api.Delete, src, "")), api.Done)
				}
			}
		})
	}
}

func TestRecentFailure(t *testing.T) {
	for _, age := range []time.Duration{0, 10 * time.Second} {
		m := manager(t, t.TempDir())
		dir := t.TempDir()
		first := startOrder(t, m, "", orderSpec(api.Copy, dir+"/missing", t.TempDir()))
		if wait(t, m, first, api.Done).ErrorCount == 0 {
			t.Fatal("expected error")
		}
		m.mu.Lock()
		m.jobs[first].Job.Finished -= int64(age)
		m.mu.Unlock()
		next := startOrder(t, m, "", orderSpec(api.Delete, dir, ""))
		if age == 0 {
			unfinished(t, m, next)
			check(t, m.Action("", first, "forget", api.Answer{}))
			check(t, m.Action("", next, "retry", api.Answer{}))
			unfinished(t, m, next)
			_, err := os.Stat(dir)
			check(t, err)
		} else {
			wait(t, m, next, api.Done)
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatal(err)
			}
		}
	}
}

func TestNoTrashThenDelete(t *testing.T) {
	dir := t.TempDir()
	m, err := New(t.TempDir(), &blockedDisk{FS: &local.FS{}}, nil)
	check(t, err)
	defer m.Close()
	trash := startOrder(t, m, "", orderSpec(api.Trash, dir, ""))
	j := wait(t, m, trash, api.Done)
	if len(j.Errors) != 1 || j.Errors[0].Code != files.NoTrash {
		t.Fatal(j)
	}
	wait(t, m, startOrder(t, m, "", orderSpec(api.Delete, dir, "")), api.Done)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestAttemptWhileWaiting(t *testing.T) {
	for _, retry := range []bool{false, true} {
		state, dir, out := t.TempDir(), t.TempDir(), t.TempDir()
		m := manager(t, state)
		for _, p := range []string{"a", "b"} {
			check(t, os.WriteFile(dir+"/"+p, []byte("data"), 0600))
			check(t, os.WriteFile(out+"/"+p, []byte("old"), 0600))
		}
		first := startOrder(t, m, "", orderSpec(api.Copy, dir+"/a", out))
		second := startOrder(t, m, "", orderSpec(api.Copy, dir+"/b", out))
		wait(t, m, first, api.Asking)
		wait(t, m, second, api.Asking)
		next := startOrder(t, m, "", orderSpec(api.Delete, dir, ""))
		wait(t, m, next, api.Waiting)
		if retry {
			check(t, m.Action("", next, "pause", api.Answer{}))
			check(t, m.Action("", first, "cancel", api.Answer{}))
			wait(t, m, first, api.Cancelled)
			check(t, m.Action("", first, "retry", api.Answer{}))
			wait(t, m, first, api.Waiting)
		} else {
			check(t, m.Action("", first, "answer", api.Answer{Conflicts: api.Overwrite}))
			wait(t, m, first, api.Done)
			check(t, m.Action("", first, "forget", api.Answer{}))
		}
		m.Close()
		m = manager(t, state)
		m.Restart()
		wait(t, m, second, api.Asking)
		if retry {
			wait(t, m, next, api.Paused)
			check(t, m.Action("", next, "resume", api.Answer{}))
			unfinished(t, m, next)
		} else {
			wait(t, m, next, api.Waiting)
		}
		check(t, m.Action("", second, "answer", api.Answer{Conflicts: api.Overwrite}))
		wait(t, m, second, api.Done)
		if retry {
			wait(t, m, first, api.Asking)
			check(t, m.Action("", first, "answer", api.Answer{Conflicts: api.Overwrite}))
			wait(t, m, first, api.Done)
			check(t, m.Action("", next, "retry", api.Answer{}))
		}
		wait(t, m, next, api.Done)
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
}

func TestForgetWhileWaitingJobIsCancelled(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	m := manager(t, t.TempDir())
	var copies []string
	for _, name := range []string{"/a", "/b"} {
		check(t, os.WriteFile(dir+name, []byte("new"), 0600))
		check(t, os.WriteFile(out+name, []byte("old"), 0600))
		copies = append(copies, startOrder(t, m, "", orderSpec(api.Copy, dir+name, out)))
		wait(t, m, copies[len(copies)-1], api.Asking)
	}
	next := startOrder(t, m, "", orderSpec(api.Trash, dir, ""))
	check(t, m.Action("", copies[0], "answer", api.Answer{Conflicts: api.Overwrite}))
	wait(t, m, copies[0], api.Done)
	m.mu.Lock()
	err := errors.Join(m.apply(m.jobs[next], "cancel", api.Answer{}), m.forget(m.jobs[copies[0]]))
	m.mu.Unlock()
	check(t, err)
	wait(t, m, next, api.Cancelled)
}

func TestFailedStartLeavesNoRecord(t *testing.T) {
	state := t.TempDir()
	m := manager(t, state)
	// The record can be written here, but the folder cannot be opened to flush it.
	check(t, os.Chmod(state+"/jobs", 0300))
	_, err := m.Start("", orderSpec(api.Delete, t.TempDir(), ""))
	check(t, os.Chmod(state+"/jobs", 0700))
	left, readErr := os.ReadDir(state + "/jobs")
	check(t, readErr)
	if err == nil || len(left) != 0 {
		t.Fatal(err, left)
	}
}

func TestRejectedRetryDoesNotRunAfterRestart(t *testing.T) {
	state, dir := t.TempDir(), t.TempDir()
	m := manager(t, state)
	first := startOrder(t, m, "", orderSpec(api.Copy, dir+"/late", t.TempDir()))
	wait(t, m, first, api.Done)
	next := startOrder(t, m, "", orderSpec(api.Delete, dir, ""))
	unfinished(t, m, next)
	check(t, os.WriteFile(dir+"/late", nil, 0600))
	check(t, m.Action("", first, "retry", api.Answer{}))
	wait(t, m, first, api.Done)
	check(t, os.Chmod(state+"/jobs", 0300))
	err := m.Action("", next, "retry", api.Answer{})
	check(t, os.Chmod(state+"/jobs", 0700))
	if err == nil {
		t.Fatal("expected an error")
	}
	m.Close()
	m = manager(t, state)
	m.Restart()
	unfinished(t, m, next)
}

// The size limit stops every file of the process, also the log that go test keeps for its cache.
func inOwnProcess(t *testing.T) bool {
	t.Helper()
	if os.Getenv("EASYFILE_TEST_ALONE") != "" {
		return true
	}
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^"+t.Name()+"$")
	child.Env = append(os.Environ(), "EASYFILE_TEST_ALONE=1")
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	return false
}

func TestRemovalRunsOnceOnFullDisk(t *testing.T) {
	if !inOwnProcess(t) {
		return
	}
	state, name := t.TempDir(), t.TempDir()+"/data"
	var limit unix.Rlimit
	check(t, unix.Getrlimit(unix.RLIMIT_FSIZE, &limit))
	full := func(string) { unix.Setrlimit(unix.RLIMIT_FSIZE, &unix.Rlimit{Max: limit.Max}) }
	m, err := New(state, &blockedDisk{FS: &local.FS{Changed: full}}, nil)
	check(t, err)
	order := func() string {
		check(t, os.WriteFile(name, nil, 0600))
		j, err := m.Submit("phone", orderSpec(api.Delete, name, ""), "request", nil, Aliases{})
		check(t, err)
		return j.ID
	}
	first := order()
	wait(t, m, first, api.Done)
	m.Close()
	check(t, unix.Setrlimit(unix.RLIMIT_FSIZE, &limit))
	m = manager(t, state)
	m.Restart()
	if again := order(); again != first {
		t.Fatal("the same order ran twice")
	}
}

type otherMachine struct{}

func (otherMachine) Resolve(context.Context, api.Location) (files.FS, error) {
	return remote.New(api.Peer{Key: "other"}), nil
}

func TestConnectionChangesWhileOpening(t *testing.T) {
	m, err := New(t.TempDir(), otherMachine{}, nil)
	check(t, err)
	defer m.Close()
	spec := orderSpec(api.Delete, "/data", "")
	spec.Sources[0].FS = "nas"
	for _, key := range []string{"key", ""} {
		m.peers = machines{"nas": key}
		for _, peers := range []Peers{nil, m.peers} {
			j, err := m.Submit("", spec, "", peers, Aliases{})
			check(t, err)
			if done := wait(t, m, j.ID, api.Failed); done.Errors[0].Code != files.NotFound {
				t.Fatal(done)
			}
		}
	}
}

type offlineMachine struct{}

func (offlineMachine) Resolve(context.Context, api.Location) (files.FS, error) {
	return nil, &files.Error{Code: files.Offline}
}

func TestReplacedMachineIsOffline(t *testing.T) {
	m, err := New(t.TempDir(), offlineMachine{}, nil)
	check(t, err)
	defer m.Close()
	for _, x := range []struct {
		ordered, now string
		code         files.Code
	}{
		{"key", "key", files.Offline}, {"key", "other", files.NotFound}, {"", "other", files.NotFound},
		// A connection has no key while it is being paired.
		{"key", "", files.Offline},
	} {
		m.peers = machines{"nas": x.now}
		places := orderedPlaces{m, machines{"nas": x.ordered}}
		if _, err := places.Resolve(t.Context(), api.Location{FS: "nas"}); files.CodeOf(err) != x.code {
			t.Fatal(x, err)
		}
	}
}

func TestSkipOutlivesCancelledRetry(t *testing.T) {
	m := manager(t, t.TempDir())
	dir, out := t.TempDir(), t.TempDir()
	for _, name := range []string{dir + "/a", out + "/a", out + "/b"} {
		check(t, os.WriteFile(name, nil, 0600))
	}
	move := orderSpec(api.Move, dir+"/a", out)
	move.Sources = append(move.Sources, api.Location{Path: dir + "/b"})
	id := startOrder(t, m, "", move)
	wait(t, m, id, api.Asking)
	check(t, m.Action("", id, "answer", api.Answer{Conflicts: api.Skip}))
	wait(t, m, id, api.Done)
	check(t, os.WriteFile(dir+"/b", nil, 0600))
	for range 2 {
		check(t, m.Action("", id, "retry", api.Answer{}))
		wait(t, m, id, api.Asking)
		check(t, m.Action("", id, "cancel", api.Answer{}))
		if j := wait(t, m, id, api.Cancelled); !j.Skipped {
			t.Fatal(j)
		}
	}
}

func TestLegacySkip(t *testing.T) {
	for _, x := range []struct {
		interrupted bool
		rule        api.Resolution
	}{{false, api.Ask}, {true, api.Ask}, {true, api.Overwrite}} {
		state, dir, out := t.TempDir(), t.TempDir(), t.TempDir()
		for _, name := range []string{dir + "/skipped", dir + "/failed", out + "/failed"} {
			check(t, os.WriteFile(name, nil, 0600))
		}
		old := record{Spec: orderSpec(api.Move, dir+"/skipped", out),
			Job: api.Job{ID: "old", Started: 1, Finished: time.Now().UnixNano(), State: api.Done, ErrorCount: 1}}
		old.Spec.Conflicts = x.rule
		old.Spec.Sources = append(old.Spec.Sources, api.Location{Path: dir + "/failed"})
		old.Failed = []operations.Failure{{Location: old.Spec.Sources[1]}}
		if x.interrupted {
			old.Job = api.Job{ID: "old", Started: 2, State: api.Paused}
			old.Retry, old.Failed = old.Failed, nil
		}
		check(t, config.Save(state+"/jobs/old.json", old))
		m := manager(t, state)
		m.peers = machines{"nas": "key"}
		m.Restart()
		if !strings.Contains(read(state+"/jobs/old.json"), `"nas":"key"`) {
			t.Fatal("no keys saved")
		}
		if !x.interrupted {
			m.peers = machines{"nas": "other", "phone": "paired later"}
			check(t, m.Action("", "old", "retry", api.Answer{}))
			wait(t, m, "old", api.Asking)
			if !strings.Contains(read(state+"/jobs/old.json"), `"nas":"key","phone":"paired later"`) {
				t.Fatal("wrong keys after a retry")
			}
		}
		next := startOrder(t, m, "", orderSpec(api.Delete, dir, ""))
		if x.interrupted {
			check(t, m.Action("", "old", "resume", api.Answer{}))
		}
		if x.rule == api.Overwrite {
			wait(t, m, next, api.Done)
			continue
		}
		wait(t, m, "old", api.Asking)
		check(t, m.Action("", "old", "answer", api.Answer{Conflicts: api.Overwrite}))
		wait(t, m, "old", api.Done)
		unfinished(t, m, next)
	}
}

func TestInterruptedLegacyRemoval(t *testing.T) {
	state, dir := t.TempDir(), t.TempDir()
	check(t, os.WriteFile(dir+"/extra", nil, 0600))
	first := record{Job: api.Job{ID: "old", Started: 1, Finished: 2, State: api.Done}, Spec: orderSpec(api.Copy, "/data", dir)}
	first.Spec.Conflicts = api.Overwrite
	removal := record{Job: api.Job{ID: "remove", Started: 3, State: api.Running}, Spec: orderSpec(api.Delete, dir+"/extra", ""), Planned: true}
	removal.Spec.Base = &api.Location{Path: dir}
	removal.Spec.Seen = map[string]api.Seen{"extra": {Source: *version(t, dir+"/extra")}}
	removal.Spec.After = []string{"old"}
	check(t, config.Save(state+"/jobs/old.json", first))
	check(t, config.Save(state+"/jobs/remove.json", removal))
	m := manager(t, state)
	m.Restart()
	wait(t, m, "remove", api.Failed)
}

func legacyAfter(t *testing.T) (state, extra string) {
	state, dir, out := t.TempDir(), t.TempDir(), t.TempDir()
	extra = out + "/extra"
	check(t, os.WriteFile(dir+"/data", []byte("new"), 0600))
	check(t, os.WriteFile(out+"/data", []byte("old"), 0600))
	check(t, os.WriteFile(extra, []byte("keep"), 0600))
	first := record{Job: api.Job{ID: "old", Started: 1, State: api.Asking}, Spec: orderSpec(api.Copy, dir+"/data", out)}
	removal := record{Job: api.Job{ID: "remove", Started: 2, State: api.Waiting}, Spec: orderSpec(api.Delete, extra, "")}
	removal.Spec.Base = &api.Location{Path: out}
	removal.Spec.Seen = map[string]api.Seen{"extra": {Source: *version(t, extra)}}
	removal.Spec.After = []string{"old"}
	check(t, config.Save(state+"/jobs/old.json", first))
	check(t, config.Save(state+"/jobs/remove.json", removal))
	check(t, config.Save(state+"/undo.json", []undoEntry{{JobID: "copy"}}))
	return state, extra
}

func TestLegacyAfter(t *testing.T) {
	state, extra := legacyAfter(t)
	m := manager(t, state)
	m.peers = machines{"nas": "key"}
	m.Restart()
	wait(t, m, "old", api.Asking)
	wait(t, m, "remove", api.Waiting)
	for _, name := range []string{"/jobs/remove.json", "/undo.json"} {
		if !strings.Contains(read(state+name), `"nas":"key"`) {
			t.Fatal("no keys saved", name)
		}
	}
	check(t, m.Action("", "old", "cancel", api.Answer{}))
	unfinished(t, m, "remove")
	if read(extra) != "keep" {
		t.Fatal("lost legacy comparison source")
	}
}

func TestLegacySkipOutlivesPruning(t *testing.T) {
	state, extra := legacyAfter(t)
	ended := time.Now().AddDate(0, 0, -8).UnixNano()
	copy := record{Job: api.Job{ID: "old", Started: 1, Finished: ended, State: api.Done}, Spec: orderSpec(api.Copy, extra, t.TempDir())}
	check(t, config.Save(state+"/jobs/old.json", copy))
	m := manager(t, state)
	m.Restart()
	unfinished(t, m, "remove")
	if !strings.Contains(read(state+"/undo.json"), `"Keys":{}`) {
		t.Fatal("the next start would change the history again")
	}
}

func TestLegacyRemovalCancelledOnFullDisk(t *testing.T) {
	if !inOwnProcess(t) {
		return
	}
	state, _ := legacyAfter(t)
	var limit unix.Rlimit
	check(t, unix.Getrlimit(unix.RLIMIT_FSIZE, &limit))
	check(t, unix.Setrlimit(unix.RLIMIT_FSIZE, &unix.Rlimit{Max: limit.Max}))
	m := manager(t, state)
	m.Restart()
	err := m.Action("", "remove", "cancel", api.Answer{})
	check(t, unix.Setrlimit(unix.RLIMIT_FSIZE, &limit))
	check(t, err)
	if _, err := manager(t, state).Get("", "remove"); files.CodeOf(err) != files.NotFound {
		t.Fatal("the cancelled removal came back")
	}
}

func TestQueueOwnersAndRetry(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	m := manager(t, t.TempDir())
	for _, name := range []string{"a", "b", "c", "d"} {
		check(t, os.WriteFile(dir+"/"+name, []byte("new"), 0600))
		check(t, os.WriteFile(out+"/"+name, []byte("old"), 0600))
	}
	queue := func(owner, name string) string {
		s := orderSpec(api.Copy, dir+"/"+name, out)
		s.Queue = true
		return startOrder(t, m, owner, s)
	}
	first := queue("one", "a")
	second := queue("one", "b")
	third := queue("one", "c")
	other := queue("two", "d")
	wait(t, m, first, api.Asking)
	wait(t, m, second, api.Waiting)
	wait(t, m, third, api.Waiting)
	wait(t, m, other, api.Asking)
	check(t, m.Action("one", second, "cancel", api.Answer{}))
	wait(t, m, second, api.Cancelled)
	check(t, m.Action("one", second, "retry", api.Answer{}))
	check(t, m.Action("one", first, "cancel", api.Answer{}))
	wait(t, m, third, api.Asking)
	wait(t, m, second, api.Waiting)
	check(t, m.Action("one", third, "answer", api.Answer{Conflicts: api.Skip}))
	wait(t, m, second, api.Asking)
}

func TestWaitForCancelledWriter(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	check(t, os.WriteFile(dir+"/data", []byte("original"), 0600))
	d := &blockedDisk{FS: &local.FS{}, started: make(chan struct{}), release: make(chan struct{})}
	m, err := New(t.TempDir(), d, nil)
	check(t, err)
	defer m.Close()
	first := startOrder(t, m, "", orderSpec(api.Copy, dir+"/data", out))
	<-d.started
	second := startOrder(t, m, "", orderSpec(api.Move, dir+"/data", out))
	wait(t, m, second, api.Waiting)
	check(t, m.Action("", first, "cancel", api.Answer{}))
	time.Sleep(25 * time.Millisecond)
	j, err := m.Get("", second)
	close(d.release)
	check(t, err)
	if j.State != api.Waiting || read(dir+"/data") != "original" {
		t.Fatal(j)
	}
	wait(t, m, first, api.Cancelled)
	wait(t, m, second, api.Done)
	if read(out+"/data") != "original" {
		t.Fatal("lost file")
	}
}

func TestLargeSelectionOrder(t *testing.T) {
	move := orderSpec(api.Move, "/from/object", "/to")
	for range pageSize {
		move.Sources = append(move.Sources, api.Location{Path: "/from/object"})
	}
	move.Sources = append(move.Sources, api.Location{Path: "/other/last"})
	m := Manager{jobs: map[string]*task{"move": {record: record{Spec: move, Job: api.Job{Started: 1}}}}}
	for _, name := range []string{"/from", "/other/last", "/to", "/to/object (2)", "/to/Last/child", "/to/extra", "/else"} {
		r := record{Spec: orderSpec(api.Delete, name, "")}
		m.order(&r)
		guard, wait := r.Behind["move"]
		if wait != (name != "/to/extra" && name != "/else") || guard.Clean != (name == "/from" || name == "/other/last") {
			t.Error(name, r.Behind)
		}
	}
}
