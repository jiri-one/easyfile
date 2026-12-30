package main

import (
	"maps"
	"path/filepath"
	"sync"
	"time"
)

// media collects changes for the gallery and other apps, which read a list kept by Android.
type media struct {
	mu      sync.Mutex
	paths   map[string]bool
	inside  map[string]int // paths of each folder
	changed chan struct{}
}

func newMedia() *media {
	return &media{paths: map[string]bool{}, inside: map[string]int{}, changed: make(chan struct{}, 1)}
}

func (m *media) add(name string) {
	dir := filepath.Dir(name)
	// The mark hides everything in its folder.
	if filepath.Base(name) == ".nomedia" {
		name, dir = dir, filepath.Dir(dir)
	}
	m.mu.Lock()
	if !m.paths[name] && !m.covered(name) {
		m.paths[name] = true
		if m.inside[dir]++; m.inside[dir] > 1000 {
			maps.DeleteFunc(m.paths, func(name string, _ bool) bool { return filepath.Dir(name) == dir })
			m.paths[dir] = true
		}
	}
	m.mu.Unlock()
	select {
	case m.changed <- struct{}{}:
	default:
	}
}

// Android scans a folder with everything in it.
func (m *media) covered(name string) bool {
	for dir := filepath.Dir(name); len(dir) > 1; dir = filepath.Dir(dir) {
		if m.paths[dir] {
			return true
		}
	}
	return false
}

// next waits for a quiet moment, because a scan slows copying down, but at most a minute.
func (m *media) next() []string {
	<-m.changed
	for range 60 {
		time.Sleep(time.Second)
		if len(m.changed) == 0 {
			break
		}
		<-m.changed
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	changed := []string{}
	for name := range m.paths {
		if !m.covered(name) {
			changed = append(changed, name)
		}
	}
	clear(m.paths)
	clear(m.inside)
	return changed
}
