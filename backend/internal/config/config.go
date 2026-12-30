package config

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type Dirs struct {
	Name                                         string // of the machine; empty means the host name
	Home, Config, State, Socket, Data, MountInfo string
	Storage                                      func() []string // of a phone, where cards come and go
	Changed                                      func(string)    // tells a phone, whose gallery does not notice
}

func Default() Dirs {
	home, _ := os.UserHomeDir()
	xdg := func(name, fallback string) string {
		if d := os.Getenv("XDG_" + name); filepath.IsAbs(d) {
			return d
		}
		return filepath.Join(home, fallback)
	}
	return Dirs{
		Home: home, Config: filepath.Join(xdg("CONFIG_HOME", ".config"), "easyfile"),
		State:     filepath.Join(xdg("STATE_HOME", ".local/state"), "easyfile"),
		Data:      xdg("DATA_HOME", ".local/share"),
		Socket:    filepath.Join(xdg("RUNTIME_DIR", ".cache"), "easyfile", "backend.sock"),
		MountInfo: "/proc/self/mountinfo",
	}
}

func Save(path string, v any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".save-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(v)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return err
	}
	parent, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.Sync()
}
