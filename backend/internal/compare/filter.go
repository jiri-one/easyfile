package compare

import (
	"errors"
	"path"
	"strings"
	"unicode"

	"github.com/jiri-one/easyfile/backend/internal/files"
)

type Filter []string

func Parse(patterns string) (Filter, error) {
	var filter Filter
	var name strings.Builder
	quoted := false
	for _, r := range patterns + " " {
		switch {
		case r == '"':
			quoted = !quoted
		case r == '/' || r == 0:
			return nil, &files.Error{Code: files.Invalid, Err: errors.New("leaveOut: expected names without slashes or NUL")}
		case !quoted && unicode.IsSpace(r):
			if name.Len() > 0 {
				filter = append(filter, name.String())
				name.Reset()
			}
		default:
			if r == '[' || r == '\\' {
				name.WriteByte('\\')
			}
			name.WriteRune(unicode.ToLower(r))
		}
	}
	if quoted {
		return nil, &files.Error{Code: files.Invalid, Err: errors.New("leaveOut: missing closing quote")}
	}
	return filter, nil
}

func (filter Filter) Skip(e *files.Entry) bool {
	if e == nil {
		return false
	}
	name := e.Name
	switch e.Kind {
	case files.Other:
		return true
	case files.Dir:
		if name == "lost+found" || name == ".Trash" || strings.HasPrefix(name, ".Trash-") {
			return true
		}
	default:
		if strings.HasPrefix(name, ".") && strings.HasSuffix(name, ".part") {
			return true
		}
	}
	if len(filter) != 0 {
		name = strings.ToLower(name)
		for _, pattern := range filter {
			if match, _ := path.Match(pattern, name); match {
				return true
			}
		}
	}
	return false
}
