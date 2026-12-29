package jobs

import (
	"os"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/api"
	"github.com/jiri-one/easyfile/backend/internal/files"
)

func TestWaitForOriginalFolders(t *testing.T) {
	for _, source := range []bool{false, true} {
		state, from, to := t.TempDir(), t.TempDir(), t.TempDir()
		check(t, os.WriteFile(from+"/a", []byte("data"), 0600))
		check(t, os.WriteFile(to+"/a", nil, 0600))
		m := manager(t, state)
		j, err := m.Start("", api.JobSpec{Kind: api.Move, Sources: []api.Location{{Path: from + "/a"}}, Dest: &api.Location{Path: to}})
		check(t, err)
		wait(t, m, j.ID, api.Asking)
		m.Close()
		disk := to
		if source {
			disk = from
		}
		check(t, os.Rename(disk, disk+".away"))
		defer os.Rename(disk+".away", disk)
		check(t, os.Mkdir(disk, 0700))
		m = manager(t, state)
		m.Restart()
		waiting := wait(t, m, j.ID, api.Waiting)
		if len(waiting.Errors) == 0 || waiting.Errors[0].Code != files.Offline || waiting.Errors[0].Path != disk {
			t.Fatal(waiting)
		}
		if source {
			check(t, m.Action("", j.ID, "cancel", api.Answer{}))
			wait(t, m, j.ID, api.Cancelled)
		} else {
			check(t, os.Remove(disk))
			check(t, os.Rename(disk+".away", disk))
			wait(t, m, j.ID, api.Asking)
			check(t, m.Action("", j.ID, "answer", api.Answer{Conflicts: api.Overwrite}))
			wait(t, m, j.ID, api.Done)
			b, err := os.ReadFile(to + "/a")
			if err != nil || string(b) != "data" {
				t.Fatal(err, string(b))
			}
		}
	}
}
