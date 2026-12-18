package environment

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestSoftwareEvidence(t *testing.T) {
	root := t.TempDir() + "/"
	write := func(path, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(root+path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(root+path, []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	var u unix.Utsname
	if err := unix.Uname(&u); err != nil {
		t.Fatal(err)
	}
	release := unix.ByteSliceToString(u.Release[:])
	write("proc/filesystems", "nodev\tnfsd\next4\n")
	write("boot/config-"+release, "# CONFIG_XFS_FS is not set\n")
	write("usr/lib/modules/"+release+"/modules.dep", "extra/zfs.ko.xz:\n")
	write("usr/lib/modules/"+release+"/extra/zfs.ko.xz", "")
	write("usr/sbin/exportfs", "")
	write("usr/sbin/rpc.nfsd", "")
	write("usr/bin/rclone", "")
	write("usr/bin/bash", "")
	if err := os.Chmod(root+"usr/bin/bash", 0600); err != nil {
		t.Fatal(err)
	}
	if (host{root: root}).file("usr/bin/bash", true) != "broken" {
		t.Fatal("no execute bit")
	}
	write("usr/bin/python3.13", "")
	if err := os.Symlink("python3.13", root+"usr/bin/python3"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("unknown", root+"usr/bin/ssh"); err != nil {
		t.Fatal(err)
	}
	packages := packageList("dpkg\tinstall ok installed\t1\nsmartmontools\thold ok installed\t7.1\nnfs-kernel-server\tinstall ok installed\t2\nrclone\tinstall ok installed\t\npython3-minimal\tinstall ok installed\t3\n")
	h := host{root, packages, map[string]string{"nfs-server.service": serviceState("LoadState=loaded\nActiveState=inactive\n")}, kernelSupport(root)}
	if h.kernel["xfs"] != "broken" || h.kernel["zfs"] != "inactive" || h.kernel["ext4"] != "ok" {
		t.Fatal(h.kernel)
	}
	rows := map[string]Software{}
	for _, row := range h.inventory(false) {
		if _, exists := rows[row.Name]; exists || len(row.Features) == 0 {
			t.Fatal(row)
		}
		rows[row.Name] = row
	}
	for name, want := range map[string]string{"nfs-kernel-server": "inactive", "smartmontools": "broken", "rclone": "ok", "openssh-client": "unknown", "samba": "missing", "python3-minimal": "ok"} {
		if rows[name].State != want {
			t.Fatal(name, rows[name])
		}
	}
	smart := rows["smartmontools"]
	if smart.Version != "7.1" || smart.Checks[1].State != "missing" || !slices.Contains(smart.Features, "temperature") || rows["rclone"].Version != "" {
		t.Fatal(smart)
	}
	if serviceState("LoadState=loaded\nActiveState=failed") != "broken" || serviceState("") != "unknown" {
		t.Fatal("service")
	}
	h.packages = packageList("invalid")
	for _, row := range h.inventory(false) {
		if row.State != "unknown" {
			t.Fatal(row)
		}
	}
}

func TestInstallSnapshotGuard(t *testing.T) {
	s := New("native")
	s.last = Snapshot{ScannedAt: time.Now().UnixMilli(), Software: []Software{{Name: "samba", State: "broken"}}}
	if _, err := s.Missing("smb"); err == nil {
		t.Fatal("broken")
	}
	s.last.Software[0].State = "missing"
	s.last.Failed = true
	if _, err := s.Missing("smb"); err == nil {
		t.Fatal("failed")
	}
	s.last.Failed = false
	s.last.ScannedAt = time.Now().Add(-6 * time.Minute).UnixMilli()
	if _, err := s.Missing("smb"); err == nil {
		t.Fatal("stale")
	}
}

func TestDebian13Requirements(t *testing.T) {
	// 对照 trixie 的 main、contrib 二进制包 Contents，源码包名不一定是安装目标。
	owners := map[string]string{
		"sbin/nologin": "login", "bin/wall": "bsdutils", "bin/smbstatus": "samba",
		"sbin/smbd": "samba", "bin/smbcontrol": "samba-common-bin", "bin/testparm": "samba-common-bin",
		"bin/smbclient": "smbclient", "ARCH/samba/vfs/shadow_copy2.so": "samba",
		"bin/python3": "python3-minimal", "python3/dist-packages/apt/__init__.py": "python3-apt",
		"python3/dist-packages/apt_pkg.cpython-313-ARCH.so": "python3-apt",
		"sbin/smartctl": "smartmontools",
	}
	for _, module := range []string{"credentials", "dcerpc/samr", "samba3/param", "samba3/passdb"} {
		owners["python3/dist-packages/samba/"+module+".cpython-313-ARCH.so"] = "python3-samba"
	}
	seen := map[string]string{}
	for _, r := range requirements {
		want := "optional"
		if r.name == "systemd" {
			want = "base"
		}
		if r.category != want {
			t.Errorf("%s: %s", r.name, r.category)
		}
		for _, path := range strings.Fields(r.commands + " " + r.modules) {
			if previous := seen[path]; previous != "" {
				t.Errorf("%s: %s, %s", path, previous, r.name)
			}
			seen[path] = r.name
		}
	}
	for path, want := range owners {
		if seen[path] != want {
			t.Errorf("%s: got %s, want %s", path, seen[path], want)
		}
	}
	if seen["bin/systemctl"] != "systemd" {
		t.Fatal("systemd")
	}
}

func TestDebian13Aliases(t *testing.T) {
	root := t.TempDir() + "/"
	for _, dir := range []string{"usr/bin", "usr/sbin"} {
		if err := os.MkdirAll(root+dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for path, target := range map[string]string{"usr/bin/sh": "dash", "usr/bin/python3": "python3.13", "usr/sbin/ip": "../bin/ip"} {
		if err := os.WriteFile(filepath.Join(root, filepath.Dir(path), target), nil, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, root+path); err != nil {
			t.Fatal(err)
		}
		if got := (host{root: root}).file(path, true); got != "ok" {
			t.Errorf("%s: %s", path, got)
		}
	}
}
