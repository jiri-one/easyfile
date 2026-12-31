package files

import (
	"errors"
	"io/fs"
	"syscall"
)

var ErrDiskChanged = errors.New("destination disk changed")

type Code string

const (
	Invalid        Code = "invalid"
	Unauthorized   Code = "unauthorized"
	Denied         Code = "denied"
	NotFound       Code = "not_found"
	Exists         Code = "exists"
	Changed        Code = "changed"
	TooLarge       Code = "too_large"
	NotEmpty       Code = "not_empty"
	Mounted        Code = "mounted"
	NoTrash        Code = "no_trash"
	Unfinished     Code = "unfinished"
	Uncertain      Code = "uncertain"
	Busy           Code = "busy"
	Unsupported    Code = "unsupported"
	NoSpace        Code = "no_space"
	Offline        Code = "offline"
	NeedsCode      Code = "needs_code"
	WrongCode      Code = "wrong_code"
	NeedsPassword  Code = "needs_password"
	UnknownHost    Code = "unknown_host"
	HostKeyChanged Code = "host_key_changed"
	UpdateNeeded   Code = "update_needed"
	Internal       Code = "internal"
)

type Error struct {
	Code Code
	Path string
	Err  error
}

func (e *Error) Error() string {
	message := string(e.Code)
	if e.Err != nil {
		message = e.Err.Error()
	}
	if e.Path == "" {
		return message
	}
	return e.Path + ": " + message
}

func (e *Error) Unwrap() error { return e.Err }

// Wrap gives an error of the operating system its code and path. An error that
// already has a code keeps it.
func Wrap(path string, err error) error {
	if err == nil {
		return nil
	}
	if coded, ok := errors.AsType[*Error](err); ok {
		return coded
	}
	if pathError, ok := errors.AsType[*fs.PathError](err); ok {
		err = pathError.Err
	}
	return &Error{Code: codeOf(err), Path: path, Err: err}
}

// CodeOf returns the code of an error, Internal when it has none.
func CodeOf(err error) Code {
	if coded, ok := errors.AsType[*Error](err); ok {
		return coded.Code
	}
	return codeOf(err)
}

func codeOf(err error) Code {
	switch {
	case errors.Is(err, syscall.ENOTEMPTY):
		return NotEmpty
	case errors.Is(err, fs.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		return NotFound
	case errors.Is(err, fs.ErrExist):
		return Exists
	case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EROFS):
		return Denied
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return NoSpace
	case errors.Is(err, errors.ErrUnsupported):
		return Unsupported
	case errors.Is(err, syscall.EINVAL), errors.Is(err, syscall.ENAMETOOLONG):
		return Invalid
	}
	return Internal
}
