package search

import (
	"io"
	"path"

	"github.com/jiri-one/easyfile/backend/internal/files"
)

func (s *scan) walkFS(place files.FS, folder string, entries []files.Entry) {
	for _, entry := range entries {
		if s.ctx.Err() != nil {
			return
		}
		if entry.Kind == files.File {
			s.files.Add(1)
		}
		match, descend := s.selectName(entry.Name, entry.Kind)
		if !match && !descend {
			continue
		}
		p := path.Join(folder, entry.Name)
		if match {
			s.found(p, entry, func() (io.ReadCloser, error) {
				return place.Open(s.ctx, p, 0)
			})
		}
		if descend {
			s.run(func() {
				children, err := place.List(s.ctx, p)
				if err != nil {
					s.unreadable.Add(1)
					return
				}
				s.walkFS(place, p, children)
			})
		}
	}
}
