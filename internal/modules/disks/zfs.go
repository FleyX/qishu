package disks

import (
	"context"
	"fmt"
	"golang.org/x/sys/unix"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// 只接受根和系统挂载均可追溯的布局。池成员不能同时承载系统、交换或映射设备。
func PoolDevices(ctx context.Context, members map[string]bool) (string, error) {
	inv, e := New("native")(ctx, true)
	if e != nil || inv.Partial {
		return "", os.ErrInvalid
	}
	return poolDevices(os.DirFS("/"), inv, members)
}

func poolDevices(f fs.FS, inv Inventory, members map[string]bool) (string, error) {
	roots := map[string]string{}
	partitions := map[string]swapPartition{}
	ids := ""
	found := 0
	for _, d := range inv.Items {
		if members[d.Name] {
			if d.State != "online" || d.Identity != "known" || !sameInstance(f, d.Name, d.Sequence) {
				return "", os.ErrInvalid
			}
			found++
			ids += d.Name + ":" + d.Sequence + ":" + d.Fingerprint + ";"
		}
		for _, n := range d.Nodes {
			if n.Kind == "logical" {
				if members[d.Name] {
					return "", os.ErrInvalid
				}
				continue
			}
			dev := read(f, "sys/class/block/"+n.Name+"/dev")
			if !directRoot(roots, d, n, dev, read(f, "sys/block/"+d.Name+"/"+n.Name+"/dev")) {
				return "", os.ErrInvalid
			}
			if n.Kind == "partition" && len(n.Targets) == 0 && d.State == "online" && !members[d.Name] {
				partitions["/dev/"+n.Name] = swapPartition{d.Name, d.Sequence, dev}
			}
		}
	}
	mounts := read(f, "proc/self/mountinfo")
	swaps := read(f, "proc/swaps")
	tab, err := fs.ReadFile(f, "etc/fstab")
	if err != nil || found != len(members) || !protectedLayout(mounts, roots, members) {
		return "", os.ErrInvalid
	}
	evidence, ok := swapEvidence(swaps, string(tab), func(name string) string {
		p, ok := partitions[name]
		if !ok || !sameInstance(f, p.disk, p.seq) || read(f, "sys/block/"+p.disk+"/"+filepath.Base(name)+"/dev") != p.dev {
			return ""
		}
		var st unix.Stat_t
		if unix.Lstat(name, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFBLK || fmt.Sprintf("%d:%d", unix.Major(st.Rdev), unix.Minor(st.Rdev)) != p.dev {
			return ""
		}
		return name + ":" + p.disk + ":" + p.seq + ":" + p.dev
	})
	if !ok {
		return "", os.ErrInvalid
	}
	// 挂载及交换核对期间也可能热插拔，不能沿用清单中的旧设备映射。
	for _, d := range inv.Items {
		if !sameInstance(f, d.Name, d.Sequence) {
			return "", os.ErrInvalid
		}
	}
	return fingerprint(ids + string(tab) + mounts + evidence), nil
}

type swapPartition struct{ disk, seq, dev string }

// 只接受直接分区。交换用量会自然波动，不能用于识别设备或配置。
func swapEvidence(swaps, tab string, identify func(string) string) (string, bool) {
	lines := strings.Split(swaps, "\n")
	if strings.Join(strings.Fields(lines[0]), " ") != "Filename Type Size Used Priority" {
		return "", false
	}
	var evidence strings.Builder
	for _, line := range lines[1:] {
		a := strings.Fields(line)
		if len(a) != 5 || a[1] != "partition" {
			return "", false
		}
		size, e := strconv.ParseUint(a[2], 10, 64)
		used, u := strconv.ParseUint(a[3], 10, 64)
		_, priority := strconv.ParseInt(a[4], 10, 32)
		id := identify(a[0])
		if id == "" || e != nil || size == 0 || u != nil || used > size || priority != nil {
			return "", false
		}
		fmt.Fprintf(&evidence, "active %s %s %s\n", id, a[2], a[4])
	}
	for line := range strings.SplitSeq(tab, "\n") {
		a := strings.Fields(strings.SplitN(line, "#", 2)[0])
		if len(a) == 0 {
			continue
		}
		if len(a) < 4 || a[2] == "zfs" || strings.HasPrefix(a[0], "/dev/zvol/") {
			return "", false
		}
		if a[2] != "swap" {
			continue
		}
		src := a[0]
		for _, key := range []string{"UUID", "PARTUUID", "LABEL", "PARTLABEL"} {
			if value, ok := strings.CutPrefix(src, key+"="); ok {
				src = "/dev/disk/by-" + strings.ToLower(key) + "/" + value
			}
		}
		if strings.HasPrefix(src, "/dev/disk/by-") {
			if filepath.Clean(src) != src || strings.Count(src, "/") != 4 {
				return "", false
			}
			target, e := os.Readlink(src)
			if e != nil || target != "../../"+filepath.Base(target) {
				return "", false
			}
			src = "/dev/" + filepath.Base(target)
		}
		id := identify(src)
		if id == "" {
			return "", false
		}
		fmt.Fprintf(&evidence, "configured %s\n", id)
	}
	return evidence.String(), true
}

func protectedLayout(mounts string, roots map[string]string, members map[string]bool) bool {
	root := false
	for line := range strings.SplitSeq(mounts, "\n") {
		a := strings.Fields(line)
		if len(a) < 10 {
			return false
		}
		dev, p, kind := a[2], a[4], a[len(a)-3]
		if kind == "btrfs" || members[roots[dev]] || !strings.HasPrefix(dev, "0:") && roots[dev] == "" {
			return false
		}
		if p == "/" {
			if roots[dev] == "" || kind != "ext4" && kind != "xfs" {
				return false
			}
			root = true
		}
		if kind == "zfs" && (!validTarget(p) || a[3] != "/") {
			return false
		}
	}
	return root
}

// 先排除已有挂载，再检查目录，避免沿挂载或符号链接进入其他文件系统。
func FreeMountIdentity(path string) string {
	if !validTarget(path) {
		return ""
	}
	b, e := os.ReadFile("/proc/self/mountinfo")
	if e != nil {
		return ""
	}
	for line := range strings.SplitSeq(strings.TrimSpace(string(b)), "\n") {
		a := strings.Fields(line)
		if len(a) < 10 || a[4] != "/" && overlaps(path, a[4]) {
			return ""
		}
	}
	tab, e := os.ReadFile("/etc/fstab")
	if e != nil {
		return ""
	}
	if !freeFstab(path, string(tab), string(b)) {
		return ""
	}
	for _, dir := range mountDirs {
		entries, e := os.ReadDir(dir)
		if os.IsNotExist(e) && dir != units {
			continue
		}
		if e != nil {
			return ""
		}
		for _, entry := range entries {
			name := entry.Name()
			if !strings.HasSuffix(name, ".mount") && !strings.HasSuffix(name, ".automount") {
				continue
			}
			n := strings.TrimSuffix(strings.TrimSuffix(name, ".automount"), ".mount")
			target := strings.TrimSuffix(unitName(path), ".mount")
			if n == target || strings.HasPrefix(n, target+"-") || strings.HasPrefix(target, n+"-") {
				return ""
			}
		}
	}
	if !safeParents(path) || !safeDir(path) || !empty(path) {
		return ""
	}
	info, e := os.Lstat(path)
	if e != nil || !info.IsDir() {
		return ""
	}
	st := info.Sys().(*syscall.Stat_t)
	return fingerprint(fmt.Sprintf("%s %d %d %v", path, st.Dev, st.Ino, st.Ctim))
}

// fstab 路径不做猜测性解码。逐段排除别名，遇到其他挂载不继续进入。
func freeFstab(path, tab, mounts string) bool {
	mounted := map[string]bool{}
	for line := range strings.SplitSeq(mounts, "\n") {
		if a := strings.Fields(line); len(a) >= 10 {
			mounted[a[4]] = true
		}
	}
	for line := range strings.SplitSeq(tab, "\n") {
		a := strings.Fields(strings.SplitN(line, "#", 2)[0])
		if len(a) == 0 {
			continue
		}
		if len(a) < 4 {
			return false
		}
		target := a[1]
		if target == "/" || a[2] == "swap" && target == "none" {
			continue
		}
		if !filepath.IsAbs(target) || filepath.Clean(target) != target || strings.Contains(target, "\\") || overlaps(path, target) {
			return false
		}
		current := ""
		for part := range strings.SplitSeq(target[1:], "/") {
			if mounted[current] {
				return false
			}
			current += "/" + part
			if mounted[current] {
				continue
			}
			st, err := os.Lstat(current)
			if err != nil || !st.IsDir() {
				return false
			}
		}
	}
	return true
}
