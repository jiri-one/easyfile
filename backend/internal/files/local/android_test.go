package local

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"unsafe"

	"github.com/jiri-one/easyfile/backend/internal/files"
	"golang.org/x/sys/unix"
)

// Android 11 ends an app that uses a system call newer than Linux 5.5, and its kernels want a path for every time.
func TestSystemCallsOfAndroid(t *testing.T) {
	if os.Getenv("EASYFILE_OLD_SYSTEM_CALLS") == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestSystemCallsOfAndroid$")
		cmd.Env = append(os.Environ(), "EASYFILE_OLD_SYSTEM_CALLS=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
		return
	}
	dir, ctx := t.TempDir(), t.Context()
	disk := &FS{Home: dir, DataDir: dir + "/data"}
	_, err := disk.Stat(ctx, dir) // keeps the names of the owner and the group, which glibc looks up with newer calls
	must(t, err)

	runtime.LockOSThread()
	filter := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS},
		{Code: unix.BPF_JMP | unix.BPF_JGE | unix.BPF_K, K: unix.SYS_CLOSE_RANGE, Jf: 1},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_TRAP},
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_UTIMENSAT, Jf: 3},
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 16 + 3*8},
		{Code: unix.BPF_JMP | unix.BPF_JSET | unix.BPF_K, K: unix.AT_EMPTY_PATH, Jf: 1},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.EINVAL)},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
	}
	program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	must(t, unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0))
	_, _, code := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER,
		unix.SECCOMP_FILTER_FLAG_TSYNC, uintptr(unsafe.Pointer(&program)))
	if code != 0 {
		t.Fatal(code)
	}

	mode, modified := uint32(0750), int64(1e9)
	folder, file := dir+"/folder", dir+"/folder/file"
	must(t, disk.Mkdir(ctx, folder, 0700))
	exact := files.Attributes{Modified: new(int64(1e9 + 1))}
	must(t, disk.Put(ctx, file, strings.NewReader("text"), files.PutOptions{Size: 4, Part: "id", Attributes: exact}))
	entry, err := disk.Stat(ctx, file)
	must(t, err)
	must(t, disk.Copy(ctx, file, folder+"/copy", entry.Entry, files.PutOptions{Size: 4}, func(int64) error { return nil }))
	if copied, err := disk.Stat(ctx, folder+"/copy"); err != nil || copied.Entry.Modified != *exact.Modified {
		t.Fatal(copied.Entry.Modified, err)
	}
	must(t, disk.Symlink(ctx, "file", folder+"/link"))
	must(t, disk.SetAttributes(ctx, folder, files.Attributes{Mode: &mode, Modified: &modified}))
	must(t, disk.Rename(ctx, file, dir+"/moved", false))
	id, err := disk.Trash(ctx, dir+"/moved")
	must(t, err)
	must(t, disk.Restore(ctx, []string{id}))
	must(t, disk.Remove(ctx, dir+"/moved"))
	_, err = disk.List(ctx, folder)
	must(t, err)
	_, err = disk.Space(ctx, folder)
	must(t, err)
}
