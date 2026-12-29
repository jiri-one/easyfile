package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/files"
)

type slowDisk struct{ files.Disk }

func (slowDisk) Flush(context.Context) error {
	time.Sleep(2 * diskLifetime)
	return nil
}
func (slowDisk) Close() error { return nil }

func TestDiskStaysOpenDuringLongFlush(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var s Server
		reply, err := s.disks.keep(context.Background(), "", slowDisk{})
		if err != nil {
			t.Fatal(err)
		}
		flush := func() int {
			body := strings.NewReader(`{"id":"` + reply.(map[string]string)["id"] + `"}`)
			w := httptest.NewRecorder()
			s.syncFolder(w, httptest.NewRequest("POST", "/v1/sync", body))
			return w.Code
		}
		for range 2 {
			if code := flush(); code != http.StatusNoContent {
				t.Fatal(code)
			}
		}
		time.Sleep(diskLifetime + time.Second)
		if code := flush(); code != http.StatusNotFound {
			t.Fatal("unused disk stayed open", code)
		}
	})
}

func TestFullDiskTableIsTemporary(t *testing.T) {
	var table diskTable
	defer table.close()
	for i := range 33 {
		_, err := table.keep(t.Context(), "device", slowDisk{})
		if want := i == 32; want != (files.CodeOf(err) == files.Offline) {
			t.Fatal(i, err)
		}
	}
}
