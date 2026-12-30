package api

import "github.com/jiri-one/easyfile/backend/internal/files"

type Compare struct {
	Left     Location `json:"left"`
	Right    Location `json:"right"`
	Content  bool     `json:"content"`
	LeaveOut string   `json:"leaveOut"`
}

type Seen struct {
	Source FileVersion  `json:"source"`
	Dest   *FileVersion `json:"dest,omitempty"`
	Tree   *TreeSize    `json:"tree,omitempty"`
}

type FileVersion struct {
	Kind     files.Kind `json:"kind"`
	Size     *int64     `json:"size,omitempty"`
	Modified *int64     `json:"modified,omitempty"`
	Target   string     `json:"target,omitempty"`
}

func (v FileVersion) Matches(e files.Entry) bool {
	return v.Kind == e.Kind && v.Target == e.Target && v.Size != nil && *v.Size == e.Size &&
		v.Modified != nil && files.EqualTime(*v.Modified, e.Modified)
}

type Difference struct {
	Path     string           `json:"path,omitempty"`
	Left     *files.Entry     `json:"left,omitempty"`
	Right    *files.Entry     `json:"right,omitempty"`
	Newer    string           `json:"newer,omitempty"`
	Tree     *TreeSize        `json:"tree,omitempty"`
	LeftOut  bool             `json:"leftOut,omitempty"`
	Side     string           `json:"side,omitempty"`
	Error    *Error           `json:"error,omitempty"`
	Progress *CompareProgress `json:"progress,omitempty"`
	Done     *CompareDone     `json:"done,omitempty"`
}

type CompareProgress struct {
	Files int64 `json:"files"`
	Bytes int64 `json:"bytes"`
}

type CompareDone struct {
	Same  int64 `json:"same"`
	Left  int64 `json:"left"`
	Right int64 `json:"right"`
}

type Checksum struct {
	SHA256 string `json:"sha256,omitempty"`
	Error  *Error `json:"error,omitempty"`
}
