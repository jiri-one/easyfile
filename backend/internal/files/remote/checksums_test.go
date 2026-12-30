package remote

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/files"
)

func TestChecksumStream(t *testing.T) {
	one := fmt.Sprintf("{\"sha256\":%q}\n", strings.Repeat("a", 64))
	for reply, want := range map[string]files.Code{
		"old": files.UpdateNeeded, one: files.Offline, one + one + one: files.Invalid,
		one + "{}\n": files.Invalid, one + `{"sha256":"bad"}`: files.Invalid,
		one + `{"error":{"code":"unknown"}}`: files.Invalid,
	} {
		c := serve(t, func(w http.ResponseWriter, r *http.Request) {
			if reply == "old" {
				http.NotFound(w, r)
				return
			}
			fmt.Fprint(w, reply)
		})
		err := c.Checksums(t.Context(), []string{"/a", "/b"}, func(int, string, error) {})
		if files.CodeOf(err) != want {
			t.Error(reply, err, want)
		}
	}
}
