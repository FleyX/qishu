package disks

import (
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func TestReplacementChecks(t *testing.T) {
	empty := []byte(`{"signatures":[]}`)
	var warning warningFlag
	warning.Write([]byte("read error"))
	if !signatureFree(empty, false) || signatureFree(empty, warning) {
		t.Fatal("warning ignored")
	}
	for _, bad := range []string{`{}`, `{"signatures":null}`, `{"signatures":[{}]}`, `{"signatures":[],"signatures":[]}`} {
		if signatureFree([]byte(bad), false) {
			t.Fatal(bad)
		}
	}
	alias := "/dev/disk/by-id/wwn-123"
	for _, src := range []string{"/dev/../etc/passwd", "/dev/disk/by-id/../../sda", "/dev/disk/by-id//bad", "/dev/fd/1", "/dev/mapper/root", "/dev/sda/"} {
		if fstabDevice(src, func(string) (string, error) { t.Fatal(src); return "", nil }) != "" {
			t.Fatal(src)
		}
	}
	for _, dst := range []string{"../../../sda", "../../fd/1", "/dev/sda", "../../..", "../../sda1"} {
		got := fstabDevice(alias, func(string) (string, error) { return dst, nil })
		if (got != "" && got != "/dev/sda1") || (got != "") != (dst == "../../sda1") {
			t.Fatal(dst, got)
		}
	}
}

func TestAbsentOpticalDrive(t *testing.T) {
	const entry = "/dev/sr0 /media/cdrom0 udf,iso9660 user,noauto 0 0"
	for _, err := range []error{nil, unix.EACCES, unix.ENOENT} {
		if absentOpticalDrive(strings.Fields(entry), func(string, *unix.Stat_t) error { return err }) != (err == unix.ENOENT) {
			t.Fatal(err)
		}
	}
	for _, line := range []string{
		"/dev/sr0", entry + " extra", strings.Replace(entry, "sr0", "sda", 1),
		strings.Replace(entry, "sr0", "disk/../sr0", 1),
		strings.Replace(entry, "udf,iso9660", "ext4", 1),
		strings.Replace(entry, "noauto", "auto", 1),
	} {
		if absentOpticalDrive(strings.Fields(line), func(string, *unix.Stat_t) error { return unix.ENOENT }) {
			t.Fatal(line)
		}
	}
}
