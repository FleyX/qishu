package disks

import (
	"testing"
	"testing/fstest"
)

func TestDeleteBootProtection(t *testing.T) {
	root := "1 0 8:1 / / rw - ext4 /dev/sda1 rw"
	files := fstest.MapFS{
		"proc/1/mountinfo":    {Data: []byte(root)},
		"proc/self/mountinfo": {Data: []byte(root)},
		"proc/cmdline":        {Data: []byte("root=/dev/sda1")},
		"etc/fstab":           {Data: []byte("UUID=demo / ext4 defaults 0 1")},
		"etc/crypttab":        {Data: []byte("# no mappings")},
	}
	first := deleteBootEvidence(files, "disk:1")
	if first == "" || first == deleteBootEvidence(files, "disk:2") {
		t.Fatal("identity")
	}
	for path, bad := range map[string]string{"proc/1/mountinfo": root + "\n2 0 8:2 / /boot rw - ext4 /dev/sdb1 rw", "proc/self/mountinfo": "", "proc/cmdline": "root=ZFS=tank/root", "etc/fstab": "/dev/zd0 /boot ext4 defaults 0 0", "etc/crypttab": "data /dev/zvol/tank/volume none luks"} {
		before := files[path].Data
		files[path].Data = []byte(bad)
		if deleteBootEvidence(files, "disk:1") != "" {
			t.Fatal(path)
		}
		files[path].Data = before
	}
	delete(files, "etc/crypttab")
	if deleteBootEvidence(files, "disk:1") == "" {
		t.Fatal("optional crypttab")
	}
}
