package server

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"strings"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files/local"
	"github.com/jiri-one/easyfile/backend/internal/peer"
)

func TestLateRequests(t *testing.T) {
	must := func(t *testing.T, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	job := func(kind api.JobKind, to, source string) func(*testing.T, *Server, string) string {
		return func(t *testing.T, pc *Server, dir string) string {
			name := dir + "/" + source
			spec := &api.JobSpec{Kind: kind, Conflicts: api.Overwrite, Sources: []api.Location{{FS: "phone", Path: name}}}
			if kind == api.Delete {
				// With files of two machines the job stays here.
				other := t.TempDir() + "/data"
				writeFiles(t, "", other)
				spec.Sources = append(spec.Sources, api.Location{FS: "nas", Path: other})
			} else {
				spec.Dest = &api.Location{FS: to, Path: t.TempDir()}
			}
			cleanJob(t, pc, "jobs", spec)
			return name
		}
	}
	copyFolders := func(count int) func(*testing.T, *Server, string) string {
		return func(t *testing.T, pc *Server, dir string) string {
			spec := &api.JobSpec{Kind: api.Copy, Dest: &api.Location{FS: "phone", Path: dir}}
			for i := range count {
				name := fmt.Sprintf("%s/copied%d", t.TempDir(), i)
				must(t, os.Mkdir(name, 0755))
				spec.Sources = append(spec.Sources, api.Location{Path: name})
			}
			cleanJob(t, pc, "jobs", spec)
			must(t, os.Remove(dir+"/copied0"))
			return dir + "/copied0"
		}
	}
	for name, use := range map[string]func(t *testing.T, pc *Server, dir string) string{
		"move a file here":                 job(api.Move, "", "file"),
		"move a folder here":               job(api.Move, "", "folder"),
		"move a file to another machine":   job(api.Move, "nas", "file"),
		"move a folder to another machine": job(api.Move, "nas", "folder"),
		"delete a file":                    job(api.Delete, "", "file"),
		"delete a folder":                  job(api.Delete, "", "folder"),
		"copy a folder":                    copyFolders(1),
		"copy two folders":                 copyFolders(2),
		"merge into a folder": func(t *testing.T, pc *Server, dir string) string {
			source := t.TempDir() + "/folder"
			must(t, os.Mkdir(source, 0755))
			cleanJob(t, pc, "jobs", &api.JobSpec{Kind: api.Move, Sources: []api.Location{{Path: source}}, Dest: &api.Location{FS: "phone", Path: dir}})
			return ""
		},
		"unpack a folder": func(t *testing.T, pc *Server, dir string) string {
			source, archive := t.TempDir()+"/unpacked", api.Location{Path: t.TempDir() + "/a.zip"}
			must(t, os.Mkdir(source, 0755))
			cleanJob(t, pc, "jobs", &api.JobSpec{Kind: api.Pack, Sources: []api.Location{{Path: source}}, Dest: &archive})
			cleanJob(t, pc, "jobs", &api.JobSpec{Kind: api.Unpack, Sources: []api.Location{archive}, Dest: &api.Location{FS: "phone", Path: dir}})
			must(t, os.Remove(dir+"/unpacked"))
			return dir + "/unpacked"
		},
		"undo a new folder": func(t *testing.T, pc *Server, dir string) string {
			call(t, pc, "POST", "mkdir", fmt.Sprintf(`{"fs":"phone","path":%q}`, dir+"/new"), 204)
			cleanJob(t, pc, "undo", nil)
			return dir + "/new"
		},
		"undo a new name": func(t *testing.T, pc *Server, dir string) string {
			call(t, pc, "POST", "rename", fmt.Sprintf(`{"fs":"phone","from":%q,"to":%q}`, dir+"/file", dir+"/new"), 204)
			cleanJob(t, pc, "undo", nil)
			must(t, os.Remove(dir+"/file"))
			return dir + "/new"
		},
		"undo a merged folder": func(t *testing.T, pc *Server, dir string) string {
			dest := t.TempDir()
			must(t, os.Mkdir(dest+"/folder", 0755))
			cleanJob(t, pc, "jobs", &api.JobSpec{Kind: api.Move, Conflicts: api.Overwrite, Sources: []api.Location{{FS: "phone", Path: dir + "/folder"}},
				Dest: &api.Location{Path: dest}})
			cleanJob(t, pc, "undo", nil)
			must(t, os.Remove(dir+"/folder"))
			return dir + "/folder"
		},
		"move within a machine": func(t *testing.T, pc *Server, dir string) string {
			other := t.TempDir() + "/other"
			writeFiles(t, "", other)
			cleanJob(t, pc, "jobs", &api.JobSpec{Kind: api.Move, Sources: []api.Location{{FS: "phone", Path: dir + "/file"}, {Path: other}},
				Dest: &api.Location{FS: "phone", Path: dir + "/folder"}})
			must(t, os.Remove(dir+"/folder/file"))
			return dir + "/file"
		},
	} {
		t.Run(name, func(t *testing.T) {
			pc, phone, nas := testServer(t), testServer(t), testServer(t)
			defer func() { pc.Jobs.Close(); pc.closeNetwork() }()
			late := make(chan *http.Request, 8)
			ordinary := phone.Mux
			phone.Mux = http.NewServeMux()
			phone.Mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + path.Base(r.URL.Path) {
				case "DELETE entry", "POST rename", "POST attributes":
					body, err := io.ReadAll(r.Body)
					if err != nil {
						t.Error(err)
					}
					again := r.Clone(context.WithoutCancel(r.Context()))
					again.Body = io.NopCloser(bytes.NewReader(body))
					late <- again
					r.Body = io.NopCloser(bytes.NewReader(body))
				}
				ordinary.ServeHTTP(w, r)
			})
			connectPeer(t, pc, phone, "phone", true)
			connectPeer(t, pc, nas, "nas", true)
			dir := t.TempDir()
			writeFiles(t, "old", dir+"/file")
			must(t, os.Mkdir(dir+"/folder", 0755))
			name := use(t, pc, dir)
			close(late)
			var requests []*http.Request
			for r := range late {
				requests = append(requests, r)
			}
			if name == "" {
				// The mark that tells whether two folders are the same one.
				name = requests[0].URL.Query().Get("path")
			}
			if _, err := os.Lstat(name); !os.IsNotExist(err) {
				t.Fatal(err)
			}
			writeFiles(t, "newer file", name)
			refused := false
			for _, r := range requests {
				reply := httptest.NewRecorder()
				ordinary.ServeHTTP(reply, r)
				if info, err := os.Lstat(name); err != nil || info.Size() != 10 || info.Mode() != 0600 {
					t.Fatal("a late request changed a newer file", r.Method, r.URL, info, err)
				}
				refused = refused || strings.Contains(reply.Body.String(), `"changed"`)
			}
			if !refused {
				t.Fatal("no request was about the newer file")
			}
		})
	}
}

func TestGivenUpRemovalWithTicket(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	dir := t.TempDir()
	writeFiles(t, "", dir+"/file")
	for _, given := range []string{dir, dir + "/file"} {
		grant := &ticketFS{access: &peer.Access{Paths: map[string]bool{given: true}}, disk: new(local.FS)}
		if err := grant.Remove(ctx, dir+"/file"); err != context.Canceled {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(dir + "/file"); err != nil {
		t.Fatal(err)
	}
}
