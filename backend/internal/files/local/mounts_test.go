package local

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jiri-one/easyfile/backend/internal/api"
)

func TestPlacesHideSystemMountsAndImages(t *testing.T) {
	f := &FS{Home: "/home/user", MountInfo: t.TempDir() + "/mounts"}
	var table strings.Builder
	add := func(path, typ, source string) {
		fmt.Fprintf(&table, "1 0 0:1 / %s ro - %s %s ro\n", path, typ, source)
	}
	for _, path := range []string{"/boot", "/boot/efi", "/dev/fd", "/sys/example", "/run/user", "/etc",
		"/var/lib/example", "/snap", "/tmp", "/usr/local"} {
		add(path, "ext4", "/dev/disk")
	}
	add("/proc/sys/fs/binfmt_misc", "autofs", "systemd")
	add("/mnt/snapshot", "squashfs", "/dev/loop22")
	add("/mnt/readonly", "erofs", "/dev/loop3")
	add("/mnt/image", "iso9660", "/dev/loop1")
	add("/home", "ext4", "/dev/disk")
	add("/mnt/work", "autofs", "systemd")
	add("/mnt/work", "ext4", "/dev/drive")
	add("/mnt/other", "autofs", "systemd")
	add("/run/media/user/image", "iso9660", "/dev/loop3")
	add("/media/cd", "iso9660", "/dev/sr0")
	add("/srv/share", "nfs4", "nas:/share")
	add("/home/user/work", "fuse.sshfs", "nas:/work")
	add("/tmp2", "ext4", "/dev/disk")
	must(t, os.WriteFile(f.MountInfo, []byte(table.String()), 0600))
	want := []api.Place{
		{Path: f.Home, Kind: api.Home}, {Path: "/", Kind: api.Root},
		{Path: "/mnt/work", Kind: api.Disk}, {Path: "/mnt/other", Kind: api.Network},
		{Path: "/run/media/user/image", Kind: api.Removable}, {Path: "/media/cd", Kind: api.Removable},
		{Path: "/srv/share", Kind: api.Network}, {Path: "/home/user/work", Kind: api.Network},
		{Path: "/tmp2", Kind: api.Disk},
	}
	got, err := f.Places(t.Context())
	must(t, err)
	if !slices.Equal(got, want) {
		t.Fatal(got)
	}
	f.Home = "/elsewhere"
	got, err = f.Places(t.Context())
	must(t, err)
	if !slices.Contains(got, api.Place{Path: "/home", Kind: api.Disk}) {
		t.Fatal(got)
	}
}
