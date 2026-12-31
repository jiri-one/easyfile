package jobs

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math/rand/v2"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

const none = "no such file"

func read(name string) string {
	data, err := os.ReadFile(name)
	if err != nil {
		return none
	}
	return string(data)
}

type userFile struct {
	data        string
	newer, late bool
}

// trial is one random job with everything that happens to it.
type trial struct {
	*testing.T
	rng                   *rand.Rand
	from, to, away, state string
	wanted                map[string]string
	beforeRetry           map[string]bool
	theirs                map[string]userFile
	gone                  map[string]bool
	temporary             string
	habit                 int
	spec                  api.JobSpec
	answer                api.Answer
	rule                  api.Resolution
	disk                  *fragile
	job                   api.Job
	removal               api.Job
}

const (
	addsTargets = iota + 1
	addsSources
	takesSources
	swapsTemporary
	habits
)

// TestPowerCuts runs one random job through power cuts, disk errors, orderly stops and changes made by the user for each seed.
// EASYFILE_SEEDS=1000-9000 tries others.
func TestPowerCuts(t *testing.T) {
	first, last := 1, 200
	if text := os.Getenv("EASYFILE_SEEDS"); text != "" {
		if _, err := fmt.Sscanf(text, "%d-%d", &first, &last); err != nil {
			t.Fatal(err)
		}
	}
	for seed := first; seed <= last; seed++ {
		t.Run(strconv.Itoa(seed), func(t *testing.T) {
			t.Parallel()
			x := newTrial(t, uint64(seed))
			x.run(false)
			if x.job.ErrorCount > 0 {
				x.answer = api.Answer{Conflicts: api.Overwrite}
				x.run(true)
			}
		})
	}
}

func newTrial(t *testing.T, seed uint64) *trial {
	rng, dir := rand.New(rand.NewPCG(seed, 0)), t.TempDir()
	rules := []api.Resolution{api.Ask, api.Overwrite, api.Skip, api.Rename, api.Newer}
	x := &trial{
		T: t, rng: rng, from: dir + "/from", to: dir + "/to", away: dir + "/away", state: dir + "/state", habit: rng.IntN(habits),
		wanted: make(map[string]string), theirs: make(map[string]userFile), gone: make(map[string]bool),
		answer: api.Answer{Conflicts: rules[1+rng.IntN(len(rules)-1)]}, rule: rules[rng.IntN(len(rules))],
	}
	check(t, os.MkdirAll(x.to, 0700))
	kind := []api.JobKind{api.Copy, api.Move, api.Unpack, api.Pack, api.Sync}[rng.IntN(5)]
	for range 3 + rng.IntN(25) {
		name := x.addSource()
		if kind != api.Pack && rng.IntN(6) == 0 {
			x.addTarget(x.to+name, false)
		}
	}
	x.spec = api.JobSpec{
		Kind: kind, Conflicts: x.rule, Sources: []api.Location{{Path: x.from + "/tree"}},
		Dest: &api.Location{Path: x.to, FS: []string{"", "other"}[rng.IntN(2)]},
	}
	if x.rule == api.Ask {
		x.rule = x.answer.Conflicts
	}
	switch kind {
	case api.Sync:
		x.rule, x.spec.Conflicts = api.Skip, ""
		x.spec.Base = &api.Location{Path: x.from}
		x.spec.LeaveOut = "*~"
		if x.habit != addsSources && rng.IntN(2) == 0 {
			x.spec.Sources = nil
			x.spec.Seen = map[string]api.Seen{}
			for _, name := range slices.Sorted(maps.Keys(x.wanted)) {
				x.spec.Sources = append(x.spec.Sources, api.Location{Path: x.from + name})
				check(t, os.MkdirAll(path.Dir(x.to+name), 0700))
				if _, had := x.theirs[x.to+name]; had && rng.IntN(2) == 0 {
					x.spec.Seen[name[1:]] = api.Seen{Source: *version(t, x.from+name), Dest: version(t, x.to+name)}
				}
			}
		}
	case api.Unpack:
		x.spec.Sources[0].Path = x.from + "/tree.zip"
		packTree(t, x.spec.Sources[0].Path, x.from, x.wanted)
	case api.Pack:
		x.spec.Dest.Path += "/backup" + []string{".zip", ".tar.gz", ".tar.zst"}[rng.IntN(3)]
		if rng.IntN(3) == 0 {
			x.addTarget(x.spec.Dest.Path, false)
		}
	}
	x.disk = &fragile{
		rng: rand.New(rand.NewPCG(seed, 1)), target: x.to, used: rng.IntN(3) == 0, server: rng.IntN(5) == 0,
		unit:  []time.Duration{1, 100, time.Microsecond, 10 * time.Millisecond, time.Second, 2 * time.Second}[rng.IntN(6)],
		fresh: make(map[string]int), parts: make(map[string]int64),
	}
	t.Logf("%s, %s, %d files, %d of the user, habit %d, unit %v, used %v, server %v", kind, x.rule, len(x.wanted), len(x.theirs), x.habit, x.disk.unit, x.disk.used, x.disk.server)
	return x
}

func (x *trial) write(name, data string, date time.Time) {
	check(x.T, os.MkdirAll(path.Dir(name), 0700))
	check(x.T, os.WriteFile(name, []byte(data), 0600))
	check(x.T, os.Chtimes(name, date, date))
}

func (x *trial) addSource() string {
	i := len(x.wanted)
	name := []string{"/tree/", "/tree/a/", "/tree/a/b/", "/tree/c/"}[x.rng.IntN(4)] + strconv.Itoa(i)
	size := 10 + x.rng.IntN(3000)
	if x.rng.IntN(6) == 0 {
		size += []int{64 << 10, 1 << 20}[x.rng.IntN(2)]
	}
	x.wanted[name] = strings.Repeat(fmt.Sprint(i, ";"), size)[:size]
	x.write(x.from+name, x.wanted[name], time.Unix(1_700_000_000+int64(i), x.rng.Int64N(1e9)))
	return name
}

func (x *trial) addTarget(target string, late bool) {
	file := userFile{data: "a file of the user " + target, late: late, newer: x.rng.IntN(2) == 0 && path.Dir(target) != x.to}
	date := time.Unix(1_600_000_000, 0)
	if file.newer {
		date = time.Unix(1_750_000_000, 0)
	}
	x.theirs[target] = file
	x.write(target, file.data, date)
}

func (x *trial) run(retried bool) {
	if retried && x.spec.Kind == api.Sync && x.job.State == api.Done {
		// Retrying a finished sync gives no consent to replace its earlier output.
		x.beforeRetry = make(map[string]bool)
		for name := range x.wanted {
			_, err := os.Lstat(x.to + name)
			x.beforeRetry[name] = err == nil
		}
	}
	for cuts, again := 1+x.rng.IntN(4), retried; x.job.Finished == 0 || again; cuts-- {
		x.live(cuts, again)
		again = false
		if x.job.Finished == 0 && !retried {
			x.meanwhile()
		}
	}
	x.Logf("%s with %d errors %v", x.job.State, x.job.ErrorCount, x.job.Errors)
	if x.spec.Kind == api.Pack {
		x.judgeArchive(retried)
	} else {
		x.judge(retried)
	}
}

func (x *trial) live(cuts int, retry bool) {
	d := &life{FS: &local.FS{}, fragile: x.disk, cut: make(chan struct{}), over: make(chan struct{})}
	if cuts > 0 {
		d.left.Store(int64(1 + x.rng.IntN(len(x.wanted)*[]int{4, 10, 25}[x.rng.IntN(3)])))
		if x.habit != takesSources {
			d.faults = []int{0, 20, 100}[x.rng.IntN(3)]
		}
	}
	m, err := New(x.state, d, nil)
	check(x.T, err)
	if x.spec.Kind == api.Move && x.habit != takesSources {
		d.remove = x.from
	}
	switch {
	case x.job.ID == "":
		d.ordered = make(chan struct{})
		x.job, err = m.Start("", x.spec)
		if err == nil && d.remove != "" {
			x.removal, err = m.Start("", orderSpec(api.Delete, x.from, ""))
		}
		close(d.ordered)
	case retry:
		err = m.Action("", x.job.ID, "retry", api.Answer{})
	default:
		m.Restart()
	}
	check(x.T, err)
	x.job = d.watch(x.T, m, x.job.ID, x.answer)
	if x.removal.ID != "" && x.job.Finished != 0 {
		clean := x.job.State == api.Done && x.job.ErrorCount == 0 && !x.job.Skipped
		for until := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
			x.removal, err = m.Get("", x.removal.ID)
			check(x.T, err)
			if x.removal.Finished != 0 {
				break
			}
			if time.Now().After(until) {
				x.Fatal("removal stalled")
			}
		}
		if clean && x.removal.State == api.Failed && x.removal.Errors[0].Code == files.Unfinished {
			check(x.T, m.Action("", x.removal.ID, "retry", api.Answer{}))
			x.removal = wait(x.T, m, x.removal.ID, api.Done)
		}
		_, err = os.Stat(x.from)
		if os.IsNotExist(err) != clean || (x.removal.State == api.Done) != clean {
			x.Errorf("removal after move: %v, move errors %v, skipped %t, source %v", x.removal, x.job.Errors, x.job.Skipped, err)
		}
	}
	if x.job.Finished == 0 {
		if x.rng.IntN(4) == 0 {
			m.Close()
		}
		before := x.state
		x.state += "+"
		for os.CopyFS(x.state, os.DirFS(before)) != nil {
			check(x.T, os.RemoveAll(x.state))
		}
	}
	close(d.over)
	m.Close()
	d.active.Lock()
	defer d.active.Unlock()
	if x.job.Finished == 0 && !x.disk.server {
		x.disk.cutPower(func(name string) bool { _, ok := x.theirs[name]; return ok })
	}
}

// meanwhile does what the user can do between two runs of the backend.
func (x *trial) meanwhile() {
	var saved record
	check(x.T, json.Unmarshal([]byte(read(x.state+"/jobs/"+x.job.ID+".json")), &saved))
	names := slices.Sorted(maps.Keys(x.wanted))
	name := names[x.rng.IntN(len(names))]
	switch {
	case x.habit == addsTargets:
		target := x.to + name
		if x.spec.Kind == api.Pack {
			target = x.spec.Dest.Path
		}
		if _, known := x.theirs[target]; !known && read(target) == none {
			x.addTarget(target, saved.Planned)
		}
	case x.habit == addsSources && x.spec.Kind != api.Unpack:
		x.addSource()
	case x.habit == swapsTemporary && x.spec.Kind != api.Unpack:
		os.Remove(x.temporary)
		x.temporary = x.from + []string{"/tree/", "/tree/a/", "/tree/a/b/", "/tree/c/"}[x.rng.IntN(4)] + strconv.Itoa(x.rng.IntN(30)) + "~"
		x.write(x.temporary, "temporary", time.Now())
	case x.habit == takesSources && (x.spec.Kind.IsCopy() || x.spec.Kind == api.Move) && saved.Planned:
		for name = range x.gone {
			// The backend only counts files, so another one must not leave when the first comes back.
		}
		from, to := x.from, x.away
		if x.gone[name] {
			from, to = to, from
		}
		if read(from+name) == none {
			break // The job has already moved it.
		}
		check(x.T, os.MkdirAll(path.Dir(to+name), 0700))
		check(x.T, os.Rename(from+name, to+name))
		x.gone[name] = !x.gone[name]
	}
}

// judge looks at each file separately, because one reported file must not hide its neighbours.
func (x *trial) judge(retried bool) {
	if x.job.ErrorCount == 0 && (x.job.Files.Done != x.job.Files.Total || x.job.Bytes.Done != x.job.Bytes.Total) {
		x.Error("incomplete progress:", x.job.Files, x.job.Bytes)
	}
	away := slices.Contains(slices.Collect(maps.Values(x.gone)), true)
	if !away && slices.ContainsFunc(x.job.Errors, func(e api.Error) bool { return e.Path == x.to }) {
		x.Error("misses files that are there")
	}
	for name, data := range x.wanted {
		if x.gone[name] && (retried || x.spec.Kind == api.Move) {
			continue
		}
		target := x.to + name
		now, second, third := read(target), read(target+" (2)"), read(target+" (3)")
		arrived := now == data || second == data || third == data
		user, had := x.theirs[target]
		kept := had && now == user.data
		known, exists := x.reported(name)
		replaces := x.rule == api.Overwrite || x.rule == api.Newer && !user.newer && !user.late
		if x.spec.Kind == api.Sync {
			_, replaces = x.spec.Seen[name[1:]]
			if had && !replaces && (!kept || !known && !retried) {
				x.Errorf("%s: unapproved target changed or silently skipped", name)
			}
		}
		for what, wrong := range map[string]bool{
			"lost":                              !arrived && read(x.from+name) != data && !x.gone[name],
			"damaged without a word":            now != none && now != data && !kept && !known,
			"second name damaged":               second != none && second != data && !known,
			"missing without a word":            !arrived && !had && !known,
			"skipped without a word":            !arrived && had && !known && !retried && (replaces || x.rule == api.Rename),
			"changed although it is the user's": had && !kept && !retried && !replaces,
			"taken for a file of the user":      exists && !had && !x.beforeRetry[name] && !x.disk.used && x.habit != takesSources,
			"copied twice":                      !had && second != none,
		} {
			if wrong {
				x.Errorf("%s: %s, %d of %d bytes", name, what, len(now), len(data))
			}
		}
	}
}

func (x *trial) reported(name string) (known, exists bool) {
	places := []string{x.from + name, x.to + name, x.to + name + " (2)", x.to + name + " (3)", name[1:]}
	for _, e := range x.job.Errors {
		// An error of a probe concerns its folder.
		at, _, probe := strings.Cut(e.Path, "/easyfile-probe-")
		switch {
		case at == x.to:
			known = known || x.gone[name]
		case x.spec.Kind == api.Unpack && at == x.spec.Sources[0].Path || x.spec.Kind == api.Pack && strings.HasPrefix(at, x.to):
			known = true
		case slices.ContainsFunc(places, func(p string) bool { return p == at || strings.HasPrefix(p, at+"/") }):
			known, exists = true, exists || e.Code == files.Exists && !probe
		}
	}
	return known, exists
}

func (x *trial) judgeArchive(retried bool) {
	target := x.spec.Dest.Path
	user, had := x.theirs[target]
	if had && !retried && read(target) != user.data && (x.rule == api.Skip || x.rule == api.Rename || user.late && x.rule != api.Overwrite) {
		x.Error("changed the archive of the user")
	}
	made := 0
	archives, err := filepath.Glob(x.to + "/backup*")
	check(x.T, err)
	for _, archive := range archives {
		if had && archive == target && read(archive) == user.data {
			continue
		}
		made++
		out := x.TempDir()
		m := manager(x.T, x.TempDir())
		job, err := m.Start("", api.JobSpec{Kind: api.Unpack, Sources: []api.Location{{Path: archive}}, Dest: &api.Location{Path: out}})
		check(x.T, err)
		if job = wait(x.T, m, job.ID, api.Done); job.ErrorCount > 0 {
			x.Error("damaged archive:", job.Errors)
		}
		for name, data := range x.wanted {
			known, _ := x.reported(name)
			if got := read(out + name); got != data && (got != none || !known) {
				x.Errorf("%s in the archive has %d of %d bytes", name, len(got), len(data))
			}
		}
	}
	if made == 0 && x.job.ErrorCount == 0 && (!had || x.rule != api.Skip) || made > 1 {
		x.Error("made", made, "archives")
	}
}

func packTree(t *testing.T, archive, from string, contents map[string]string) {
	out, err := os.Create(archive)
	check(t, err)
	defer out.Close()
	z := zip.NewWriter(out)
	for _, name := range slices.Sorted(maps.Keys(contents)) {
		info, err := os.Stat(from + name)
		check(t, err)
		w, err := z.CreateHeader(&zip.FileHeader{Name: name[1:], Method: zip.Deflate, Modified: info.ModTime()})
		check(t, err)
		_, err = io.WriteString(w, contents[name])
		check(t, err)
	}
	check(t, z.Close())
}
