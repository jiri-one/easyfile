package local

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/jiri-one/easyfile/backend/internal/files"
)

func ProbePartial(p, part string) (string, error) {
	tmp, err := partName(p, part)
	if err != nil {
		return "", err
	}
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err == nil {
		err = out.Close()
	} else if errors.Is(err, os.ErrExist) {
		var info os.FileInfo
		info, err = os.Lstat(tmp)
		if err == nil && info.Size() != 0 {
			err = os.ErrExist
		}
		if err == nil {
			err = checkPart(tmp, info)
		}
	}
	return Encode(filepath.Base(tmp)), files.Wrap(p, err)
}
