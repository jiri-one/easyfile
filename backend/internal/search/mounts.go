package search

import (
	"bufio"
	"context"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/jiri-one/easyfile/backend/internal/files/local"
)

type mountKind int

const (
	kernel mountKind = iota + 1
	automount
	network
)

func mounts(file string) map[string]mountKind {
	if file == "" {
		return nil
	}
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	unescape := strings.NewReplacer("\\040", " ", "\\011", "\t", "\\012", "\n", "\\134", "\\")
	out := make(map[string]mountKind)
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		left, right, ok := strings.Cut(lines.Text(), " - ")
		fields := strings.Fields(left)
		if !ok || len(fields) < 6 {
			continue
		}
		p := local.Encode(unescape.Replace(fields[4]))
		kind, _, _ := strings.Cut(right, " ")
		switch kind {
		case "proc", "sysfs", "devtmpfs", "devpts", "cgroup", "cgroup2", "debugfs", "tracefs",
			"securityfs", "configfs", "bpf", "pstore", "mqueue", "hugetlbfs", "fusectl",
			"binfmt_misc", "efivarfs", "selinuxfs", "rpc_pipefs", "nsfs":
			out[p] = kernel
		case "autofs":
			out[p] = automount
		case "nfs", "nfs4", "smb3", "cifs", "fuse.sshfs", "9p", "ceph", "davfs", "fuse.rclone":
			out[p] = network
		default:
			delete(out, p)
		}
	}
	return out
}

func (s *scan) canEnter(p string) bool {
	switch s.mounts[p] {
	case kernel:
		return false
	case network:
		// A blocked statfs on a hard NFS mount cannot be cancelled in a goroutine.
		ctx, cancel := context.WithTimeout(s.ctx, 2*time.Second)
		defer cancel()
		if exec.CommandContext(ctx, "stat", "-f", local.Decode(p)).Run() == nil {
			return true
		}
		fallthrough
	case automount:
		s.unreadable.Add(1)
		return false
	}
	return true
}
