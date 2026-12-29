// Package api holds the JSON types of the HTTP API described in docs/api.md.
package api

import "github.com/jiri-one/easyfile/backend/internal/files"

const (
	Version = 1
	Port    = 13279
	Local   = "local"
)

type Location struct {
	FS   string `json:"fs,omitempty"`
	Path string `json:"path"`
	Peer *Peer  `json:"peer,omitempty"`
}

// Peer lets the backend that runs a job reach files on another paired machine.
type Peer struct {
	Address string `json:"address"`
	Key     string `json:"key"`
	Ticket  string `json:"ticket"`
}

type Info struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	API       int    `json:"api"`
	OS        string `json:"os"`
	Key       string `json:"key"`
	Home      string `json:"home"`
	Listening bool   `json:"listening"`
}

type Settings struct {
	Name   string `json:"name"`
	Listen bool   `json:"listen"`
}

type PlaceKind string

const (
	Home      PlaceKind = "home"
	Root      PlaceKind = "root"
	Disk      PlaceKind = "disk"
	Removable PlaceKind = "removable"
	Network   PlaceKind = "network"
	Storage   PlaceKind = "storage"
)

type Place struct {
	Path string    `json:"path"`
	Kind PlaceKind `json:"kind"`
}

type Listing struct {
	Path    string        `json:"path"`
	Entries []files.Entry `json:"entries"`
	Space   *files.Space  `json:"space,omitempty"`
}

type TreeSize struct {
	Files int64 `json:"files"`
	Dirs  int64 `json:"dirs"`
	Bytes int64 `json:"bytes"`
}

type JobKind string

const (
	Copy   JobKind = "copy"
	Move   JobKind = "move"
	Trash  JobKind = "trash"
	Delete JobKind = "delete"
	Pack   JobKind = "pack"
	Unpack JobKind = "unpack"
)

type JobState string

const (
	Scanning  JobState = "scanning"
	Asking    JobState = "asking"
	Running   JobState = "running"
	Waiting   JobState = "waiting"
	Paused    JobState = "paused"
	Done      JobState = "done"
	Failed    JobState = "failed"
	Cancelled JobState = "cancelled"
)

type Resolution string

const (
	Ask       Resolution = "ask"
	Overwrite Resolution = "overwrite"
	Newer     Resolution = "newer"
	Skip      Resolution = "skip"
	Rename    Resolution = "rename"
)

type JobSpec struct {
	Kind      JobKind    `json:"kind"`
	Sources   []Location `json:"sources"`
	Dest      *Location  `json:"dest,omitempty"`
	Name      string     `json:"name,omitempty"`
	Conflicts Resolution `json:"conflicts,omitempty"`
}

type Progress struct {
	Done  int64 `json:"done"`
	Total int64 `json:"total"`
}

type Conflict struct {
	Path   string      `json:"path"`
	Source files.Entry `json:"source"`
	Dest   files.Entry `json:"dest"`
}

type Answer struct {
	Conflicts Resolution            `json:"conflicts"`
	Files     map[string]Resolution `json:"files,omitempty"`
}

type Job struct {
	ID         string     `json:"id"`
	Kind       JobKind    `json:"kind"`
	State      JobState   `json:"state"`
	Machine    string     `json:"machine"`
	Sources    []Location `json:"sources"`
	Dest       *Location  `json:"dest,omitempty"`
	Files      Progress   `json:"files"`
	Bytes      Progress   `json:"bytes"`
	Speed      int64      `json:"speed"`
	Current    string     `json:"current"`
	Started    int64      `json:"started"`
	Finished   int64      `json:"finished"`
	Conflicts  []Conflict `json:"conflicts"`
	Errors     []Error    `json:"errors"`
	ErrorCount int64      `json:"errorCount"`
}

type Error struct {
	Code    files.Code `json:"code"`
	Message string     `json:"message"`
	Path    string     `json:"path,omitempty"`
}

type ConnectionKind string

const (
	EasyFile ConnectionKind = "easyfile"
	SFTP     ConnectionKind = "sftp"
	FTP      ConnectionKind = "ftp"
)

type ConnectionState string

const (
	Offline    ConnectionState = "offline"
	Connecting ConnectionState = "connecting"
	Online     ConnectionState = "online"
)

type Connection struct {
	ID      string          `json:"id"`
	Name    string          `json:"name"`
	Kind    ConnectionKind  `json:"kind"`
	Address string          `json:"address"`
	User    string          `json:"user"`
	Path    string          `json:"path"`
	KeyFile string          `json:"keyFile"`
	State   ConnectionState `json:"state"`
	Error   *Error          `json:"error"`
}

type Connect struct {
	Code     string `json:"code,omitempty"`
	Password string `json:"password,omitempty"`
	Save     bool   `json:"save,omitempty"`
	HostKey  string `json:"hostKey,omitempty"`
}

type SSHHost struct {
	Alias   string `json:"alias"`
	Address string `json:"address"`
	User    string `json:"user"`
	KeyFile string `json:"keyFile"`
}

type Pairing struct {
	Code      string   `json:"code"`
	Expires   int64    `json:"expires"`
	Addresses []string `json:"addresses"`
}

type Device struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Paired int64  `json:"paired"`
	Seen   int64  `json:"seen"`
}

type Rights string

const (
	Read     Rights = "read"
	ReadMove Rights = "move"
	Write    Rights = "write"
)

type TicketRequest struct {
	Paths  []string `json:"paths"`
	Rights Rights   `json:"rights"`
	Holder string   `json:"holder"`
}

type Ticket struct {
	ID     string `json:"id"`
	Ticket string `json:"ticket"`
}

type Trashed struct {
	ID      string     `json:"id"`
	Name    string     `json:"name"`
	Path    string     `json:"path"`
	Deleted int64      `json:"deleted"`
	Size    int64      `json:"size"`
	Kind    files.Kind `json:"kind"`
}

type Search struct {
	Location
	Name   string `json:"name"`
	Text   string `json:"text"`
	Hidden bool   `json:"hidden"`
}

type Found struct {
	Path  string      `json:"path"`
	Entry files.Entry `json:"entry"`
}

type Undo struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

type EventType string

const (
	JobEvent          EventType = "job"
	JobRemoved        EventType = "job_removed"
	ConnectionEvent   EventType = "connection"
	ConnectionRemoved EventType = "connection_removed"
	Changed           EventType = "changed"
	Paired            EventType = "paired"
)

type Event struct {
	Type       EventType   `json:"type"`
	ID         string      `json:"id,omitempty"`
	Job        *Job        `json:"job,omitempty"`
	Connection *Connection `json:"connection,omitempty"`
	Location   *Location   `json:"location,omitempty"`
	Device     *Device     `json:"device,omitempty"`
}

type Watch struct {
	Watch []Location `json:"watch"`
}
