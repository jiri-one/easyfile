package local

import (
	"bytes"
	"context"
	"testing"
	"testing/synctest"
)

type writeAt func([]byte, int64) (int, error)

func (w writeAt) WriteAt(b []byte, offset int64) (int, error) {
	return w(b, offset)
}

func TestSynchronousWriteWindow(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const size = 17<<20 + 53
		first := make(chan struct{})
		written := make(chan int64, 18)
		out := writeAt(func(b []byte, offset int64) (int, error) {
			if offset == 0 {
				<-first
			}
			written <- offset
			return len(b), nil
		})
		var progress int64
		done := make(chan error, 1)
		go func() {
			done <- copySynchronous(t.Context(), bytes.NewReader(make([]byte, size)), out, 0, size, func(n int64) error {
				progress += n
				return nil
			})
		}()
		synctest.Wait()
		if len(written) != 7 {
			t.Error(len(written))
		}
		for len(written) > 0 {
			if offset := <-written; offset >= 8<<20 {
				t.Error("write past the window", offset)
			}
		}
		close(first)
		if err := <-done; err != nil || progress != size {
			t.Fatal(progress, err)
		}
	})
}

func TestStoppingWaitsForOutstandingWrite(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		started, release := make(chan struct{}), make(chan struct{})
		out := writeAt(func(b []byte, offset int64) (int, error) {
			if offset == 0 {
				<-started
			} else {
				close(started)
				<-release
			}
			return len(b), nil
		})
		stopped, done := make(chan struct{}), make(chan error, 1)
		go func() {
			done <- copySynchronous(t.Context(), bytes.NewReader(make([]byte, 2<<20)), out, 0, 2<<20, func(int64) error {
				close(stopped)
				return context.Canceled
			})
		}()
		<-stopped
		synctest.Wait()
		if len(done) != 0 {
			t.Error("returned while a writer was active")
		}
		close(release)
		if err := <-done; err != context.Canceled {
			t.Fatal(err)
		}
	})
}
