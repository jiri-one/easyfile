package remote

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/files"
)

func TestBatchRequiresAnAcknowledgementForEachItem(t *testing.T) {
	for _, reply := range []string{`[]`, `[null]`, `[{}]`, `[{"ok":true,"error":{"code":"denied"}}]`, `[{"ok":true,"entries":[{"name":"a/b"}]}]`} {
		client := serve(t, func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, reply) })
		_, err := client.Batch(t.Context(), "list", []BatchItem{{Path: "/box"}})
		if files.CodeOf(err) != files.Invalid {
			t.Fatal(reply, err)
		}
	}
}
