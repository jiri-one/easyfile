package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
	"github.com/jiri-one/easyfile/backend/internal/files/remote"
)

func TestSyncRequiresCompleteConsent(t *testing.T) {
	pc := testServer(t)
	defer pc.Jobs.Close()
	defer pc.closeNetwork()
	left, right := t.TempDir(), t.TempDir()
	for _, field := range []string{
		`"seen":{"file":{"source":{"kind":"file","modified":0},"dest":{"kind":"file","size":0,"modified":0}}}`,
		`"seen":{"file":{"source":{"kind":"file","size":0,"modified":0},"dest":{"kind":"file","size":0}}}`,
		`"seen":{"file":{"source":{"kind":"file","size":0,"modified":null},"dest":{"kind":"file","size":0,"modified":0}}}`,
		`"conflicts":""`, `"name":""`,
	} {
		body := fmt.Sprintf(`{"kind":"sync","base":{"path":%q},"sources":[{"path":%q}],"dest":{"path":%q},%s}`, left, left+"/file", right, field)
		call(t, pc, "POST", "jobs", body, 400)
	}
}

func TestDirectSync(t *testing.T) {
	for _, pull := range []bool{true, false} {
		t.Run(fmt.Sprint("pull=", pull), func(t *testing.T) {
			pc, a, b := testServer(t), testServer(t), testServer(t)
			defer pc.Jobs.Close()
			defer pc.closeNetwork()
			from := connectPeer(t, pc, a, "phone", true)
			to := connectPeer(t, pc, b, "nas", pull)
			left, right := t.TempDir(), t.TempDir()
			for _, p := range []string{left + "/folder/new", right + "/folder"} {
				if err := os.MkdirAll(p, 0700); err != nil {
					t.Fatal(err)
				}
			}
			for p, text := range map[string]string{left + "/folder/note": "new", right + "/folder/note": "old", left + "/folder/new/data": "sent", left + "/folder/new/ignored.tmp": "no"} {
				if err := os.WriteFile(p, []byte(text), 0600); err != nil {
					t.Fatal(err)
				}
			}
			info, err := b.Local.Stat(t.Context(), right+"/folder/note")
			if err != nil {
				t.Fatal(err)
			}
			src, err := a.Local.Stat(t.Context(), left+"/folder/note")
			if err != nil {
				t.Fatal(err)
			}
			spec := api.JobSpec{Kind: api.Sync, Base: &api.Location{FS: from, Path: left}, Dest: &api.Location{FS: to, Path: right},
				Sources: []api.Location{{FS: from, Path: left + "/folder/note"}, {FS: from, Path: left + "/folder/new"}},
				Seen: map[string]api.Seen{"folder/note": {
					Source: api.FileVersion{Kind: files.File, Size: &src.Entry.Size, Modified: &src.Entry.Modified},
					Dest:   &api.FileVersion{Kind: files.File, Size: &info.Entry.Size, Modified: &info.Entry.Modified},
				}}, LeaveOut: "*.TMP"}
			job := postJob(t, pc, "jobs", &spec)
			done := waitJob(t, pc, job.ID, api.Done)
			if done.ErrorCount != 0 || done.Base == nil || *done.Base != *spec.Base || (done.Machine == to) != pull ||
				contents(t, b.Local, right+"/folder/note") != "new" || contents(t, b.Local, right+"/folder/new/data") != "sent" {
				t.Fatal(done)
			}
			if _, err := os.Lstat(right + "/folder/new/ignored.tmp"); !os.IsNotExist(err) {
				t.Fatal(err)
			}
			waitForRevocation(t, a)
			waitForRevocation(t, b)
		})
	}
}

func TestSameMachineWithTwoConnections(t *testing.T) {
	pc, nas := testServer(t), testServer(t)
	defer pc.Jobs.Close()
	defer pc.closeNetwork()
	one := connectPeer(t, pc, nas, "one", true)
	two := connectPeer(t, pc, nas, "two", true)
	self := connectPeer(t, pc, pc, "self", true)
	root, alias := t.TempDir(), t.TempDir()+"/alias"
	if err := os.Mkdir(root+"/sub", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]api.Location{
		{{Path: root}, {FS: api.Local, Path: root + "/sub"}},
		{{FS: one, Path: root}, {FS: two, Path: root + "/sub"}},
		{{FS: one, Path: root + "/sub"}, {FS: one, Path: alias + "/sub"}},
		{{FS: one, Path: alias + "/sub"}, {FS: two, Path: root}},
		{{Path: root}, {FS: self, Path: alias}},
		{{FS: self, Path: root + "/sub"}, {Path: alias}},
	} {
		left, right := pair[0], pair[1]
		for endpoint, request := range map[string]any{
			"compare": api.Compare{Left: left, Right: right},
			"jobs":    api.JobSpec{Kind: api.Sync, Base: &left, Dest: &right, Sources: []api.Location{{FS: left.FS, Path: left.Path + "/note"}}},
		} {
			body, _ := json.Marshal(request)
			w := call(t, pc, "POST", endpoint, string(body), 400)
			if !strings.Contains(w.Body.String(), `"message":"overlap: `) {
				t.Fatal(endpoint, pair, w.Body)
			}
		}
	}
}

func TestMappedSync(t *testing.T) {
	pc, nas := testServer(t), testServer(t)
	defer pc.Jobs.Close()
	defer pc.closeNetwork()
	id := connectPeer(t, pc, nas, "nas", true)
	root := t.TempDir()
	left, right := root+"/left", root+"/right"
	for _, p := range []string{left, right} {
		if err := os.MkdirAll(p+"/dir", 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(left+"/dir/note", []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	pc.Dirs.MountInfo = t.TempDir() + "/exports"
	pc.Local.MountInfo = t.TempDir() + "/local"
	for file, table := range map[string]string{
		pc.Dirs.MountInfo:  "1 0 0:1 / " + root + " rw - nfs4 127.0.0.1:" + root + " rw\n",
		pc.Local.MountInfo: "2 0 0:2 / " + left + "/dir rw - autofs auto rw\n",
	} {
		if err := os.WriteFile(file, []byte(table), 0600); err != nil {
			t.Fatal(err)
		}
	}
	query := fmt.Sprintf(`{"left":{"path":%q},"right":{"path":%q}}`, left, right)
	w := call(t, pc, "POST", "compare", query, 200)
	if !strings.Contains(w.Body.String(), `"path":"dir/note"`) {
		t.Fatal(w.Body)
	}
	spec := api.JobSpec{Kind: api.Sync, Base: &api.Location{Path: left}, Dest: &api.Location{Path: right},
		Sources: []api.Location{{Path: left + "/dir/note"}}}
	done := cleanJob(t, pc, "jobs", &spec)
	if done.Machine != id || done.Base == nil || done.Base.FS != id || contents(t, nas.Local, right+"/dir/note") != "hello" {
		t.Fatal(done)
	}
	w = call(t, pc, "POST", "compare", query, 200)
	if !strings.Contains(w.Body.String(), `"same":1`) || strings.Contains(w.Body.String(), `"path"`) {
		t.Fatal(w.Body)
	}
}

func TestNestedTicket(t *testing.T) {
	s := testServer(t)
	defer s.Jobs.Close()
	target, err := pairDevice(t, s, startPeer(t, s))
	if err != nil {
		t.Fatal(err)
	}
	client := remote.New(target)
	defer client.Close()
	base := t.TempDir()
	if err := os.MkdirAll(base+"/dir/sub/tree", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../..", base+"/dir/sub/tree/up"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("sub", base+"/dir/link"); err != nil {
		t.Fatal(err)
	}
	req := api.TicketRequest{Paths: []string{base}, Rights: api.Write, Names: []string{"dir/sub/note", "dir/sub/tree", "dir/link/new", "dir/missing/missing"}}
	ctx := t.Context()
	for _, name := range []string{"dir/link", "dir/link/tree"} {
		d, err := client.Stat(ctx, base+"/"+name)
		if err != nil || d.Real != strings.Replace(base+"/"+name, "/dir/link", "/dir/sub", 1) {
			t.Fatal(name, d, err)
		}
	}
	var ticket api.Ticket
	for _, name := range []string{".", "dir/../x", "dir/./x", "/x", "dir//file", "dir/"} {
		bad := req
		bad.Names = []string{name}
		if err := client.JSON(ctx, "POST", "tickets", nil, bad, &ticket); files.CodeOf(err) != files.Invalid {
			t.Fatal(name, err)
		}
	}
	if err := client.JSON(ctx, "POST", "tickets", nil, req, &ticket); err != nil {
		t.Fatal(err)
	}
	target.Token = ticket.Token
	push := remote.New(target)
	defer push.Close()
	put := func(name string) error {
		return push.Put(ctx, base+"/"+name, strings.NewReader("ok"), files.PutOptions{Size: 2, Stage: strings.Repeat("a", 32)})
	}
	for _, name := range []string{"dir/sub/note", "dir/sub/tree/new"} {
		if err := put(name); err != nil {
			t.Fatal(name, err)
		}
	}
	for _, name := range []string{"dir/sub/sibling", "dir/sub/tree/up/other", "dir/link/new", "dir/missing/missing", "dir/sub", "dir/new", "note"} {
		if err := put(name); err == nil {
			t.Fatal(name)
		}
	}
	if d, err := push.Stat(ctx, base+"/dir/sub"); err != nil || d.Real != "" {
		t.Fatal(d, err)
	}
	if _, err := push.List(ctx, base+"/dir/sub"); files.CodeOf(err) != files.Unauthorized {
		t.Fatal(err)
	}
	if err := push.SetAttributes(ctx, base+"/dir/sub", files.Attributes{}); files.CodeOf(err) != files.Unauthorized {
		t.Fatal(err)
	}
	if err := push.Checksums(ctx, []string{base + "/dir/sub/note"}, func(int, string, error) {}); files.CodeOf(err) != files.Unauthorized {
		t.Fatal(err)
	}
}

func TestSyncOldRunner(t *testing.T) {
	pc, nas := testServer(t), testServer(t)
	defer pc.Jobs.Close()
	defer pc.closeNetwork()
	old := nas.Mux
	nas.Mux = http.NewServeMux()
	nas.Mux.Handle("/", old)
	nas.Mux.HandleFunc("POST /v1/jobs", func(w http.ResponseWriter, r *http.Request) {
		var spec api.JobSpec
		if decode(w, r, &spec) {
			if spec.Kind != api.Sync {
				t.Error(spec.Kind)
			}
			writeError(w, invalid)
		}
	})
	nas.Mux.HandleFunc("POST /v1/checksums", http.NotFound)
	id := connectPeer(t, pc, nas, "nas", true)
	a, b := t.TempDir(), t.TempDir()
	spec := api.JobSpec{Kind: api.Sync, Base: &api.Location{FS: id, Path: a}, Dest: &api.Location{FS: id, Path: b}, Sources: []api.Location{{FS: id, Path: a + "/file"}}}
	job := postJob(t, pc, "jobs", &spec)
	if done := waitJob(t, pc, job.ID, api.Failed); len(done.Errors) != 1 || done.Errors[0].Code != files.UpdateNeeded {
		t.Fatal(done)
	}
	body, _ := json.Marshal(api.Compare{Left: *spec.Base, Right: *spec.Dest, Content: true})
	w := call(t, pc, "POST", "compare", string(body), 409)
	if !strings.Contains(w.Body.String(), "update_needed") {
		t.Fatal(w.Body)
	}
}

func TestRemovalRequiresCompleteConsent(t *testing.T) {
	pc := testServer(t)
	defer pc.Jobs.Close()
	defer pc.closeNetwork()
	root := t.TempDir()
	name := root + "/empty"
	if err := os.WriteFile(name, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []api.JobKind{api.Delete, api.Trash} {
		for _, seen := range []string{
			"{}",
			`{"empty":{"source":{"kind":"file","modified":0}}}`,
			`{"empty":{"source":{"kind":"file","size":0}}}`,
			`{"empty":{"source":{"kind":"link","size":0,"modified":0}}}`,
			`{"empty":{"source":{"kind":"dir"}}}`,
			`{"empty":{"source":{"kind":"dir"},"tree":{"files":-1,"dirs":0,"bytes":0}}}`,
		} {
			body := fmt.Sprintf(`{"kind":%q,"base":{"path":%q},"sources":[{"path":%q}],"seen":%s}`, kind, root, name, seen)
			call(t, pc, "POST", "jobs", body, 400)
		}
	}
	if _, err := os.Stat(name); err != nil {
		t.Fatal(err)
	}
}

func TestMoveProtectsMountedFolder(t *testing.T) {
	pc, nas := testServer(t), testServer(t)
	defer pc.Jobs.Close()
	defer pc.closeNetwork()
	id := connectPeer(t, pc, nas, "nas", true)
	root := t.TempDir()
	pc.Dirs.MountInfo = t.TempDir() + "/mounts"
	table := "1 0 0:1 / " + root + " rw - nfs4 127.0.0.1:" + root + " rw\n"
	for _, mapped := range []bool{false, true} {
		dir, out := root+"/source", root+"/out"
		for _, folder := range []string{dir, out} {
			if err := os.MkdirAll(folder, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(folder+"/file", []byte(folder), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(pc.Dirs.MountInfo, []byte(table), 0600); err != nil {
			t.Fatal(err)
		}
		fs := id
		if mapped {
			fs = api.Local
		}
		move := postJob(t, pc, "jobs", &api.JobSpec{Kind: api.Move, Sources: []api.Location{{FS: fs, Path: dir + "/file"}}, Dest: &api.Location{FS: fs, Path: out}})
		if move.Machine != id {
			t.Fatal(move)
		}
		waitJob(t, pc, move.ID, api.Asking)
		if mapped {
			if err := os.Remove(pc.Dirs.MountInfo); err != nil {
				t.Fatal(err)
			}
		}
		remove := postJob(t, pc, "jobs", &api.JobSpec{Kind: api.Delete, Sources: []api.Location{{Path: dir}}})
		if remove.Machine != api.Local || remove.State != api.Waiting {
			t.Fatal(remove)
		}
		if err := pc.Jobs.Action("", move.ID, "answer", api.Answer{Conflicts: api.Skip}); err != nil {
			t.Fatal(err)
		}
		done := waitJob(t, pc, remove.ID, api.Failed)
		if done.Errors[0].Code != files.Unfinished || contents(t, pc.Local, dir+"/file") != dir {
			t.Fatal(done)
		}
	}
}
