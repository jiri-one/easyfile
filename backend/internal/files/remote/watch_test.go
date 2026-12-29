package remote

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/jiri-one/easyfile/backend/internal/api"
)

func TestPaceWatch(t *testing.T) {
	c := serve(t, func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer ws.CloseNow()
		var watch api.Watch
		if err := wsjson.Read(r.Context(), ws, &watch); err != nil {
			t.Error(err)
			return
		}
		job := &api.Job{Errors: []api.Error{{Message: strings.Repeat("x", 40<<10)}}}
		if err := wsjson.Write(r.Context(), ws, api.Event{Type: api.JobEvent, Job: job}); err != nil {
			t.Error(err)
			return
		}
		for range 3 {
			err := wsjson.Write(r.Context(), ws, api.Event{Type: api.Changed, Location: &api.Location{Path: "/box"}})
			if err != nil {
				t.Error(err)
				return
			}
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	var events []time.Time
	c.watch(ctx, "/box", func() { events = append(events, time.Now()) })
	if len(events) != 3 || events[2].Sub(events[0]) < 100*time.Millisecond {
		t.Fatal(events)
	}
}
