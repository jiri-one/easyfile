package remote

import (
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"path"
	"strings"

	"github.com/jiri-one/easyfile/backend/internal/files"
)

func PartialName(p, part string) (string, error) {
	if part == "" || len(part) > 128 || strings.ContainsAny(part, "/\x00\r\n") || part == "." || part == ".." {
		return "", &files.Error{Code: files.Invalid, Path: p}
	}
	dir, base := path.Split(p)
	name := "." + base + "." + part + ".part"
	if len(name) > 255 {
		h := sha256.Sum256([]byte(base))
		name = fmt.Sprintf(".%x.%s.part", h[:16], part)
	}
	return dir + name, nil
}

func UploadName(p string, o files.PutOptions) (string, error) {
	if !o.ValidStage() || o.Offset < 0 || (o.Size >= 0 && o.Offset > o.Size) ||
		(o.Offset > 0 && o.Part == "") || (o.Mode != nil && *o.Mode > 0777) {
		return "", &files.Error{Code: files.Invalid, Path: p}
	}
	if o.Stage != "" {
		return PartialName(p, o.Stage)
	}
	if o.Part == "" {
		o.Part = rand.Text()
	}
	return PartialName(p, o.Part)
}
