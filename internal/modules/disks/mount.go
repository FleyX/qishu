package disks

import (
	"context"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

type MountRequest struct {
	Action    string `json:"action"`
	Device    string `json:"device"`
	Path      string `json:"path"`
	Version   string `json:"version"`
	Confirmed bool   `json:"confirmed"`
}
type Volume struct {
	Device               string `json:"device"`
	Type                 string `json:"type"`
	Current              string `json:"current"`
	Boot                 string `json:"boot"`
	Target               string `json:"target"`
	Writable             bool   `json:"writable"`
	Fingerprint          string `json:"fingerprint,omitempty"`
	id, dev, seq, parent string
}
type MountResult struct {
	Code    string   `json:"code"`
	Version string   `json:"version,omitempty"`
	Items   []Volume `json:"items"`
}

var targetPattern = regexp.MustCompile(`^/(mnt|srv)(/[A-Za-z0-9_-]+)+$`)
var uuidPattern = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)
var blockPattern = regexp.MustCompile(`^[a-z][a-z0-9]{0,63}$`)

func validTarget(path string) bool {
	return targetPattern.MatchString(path) && len(unitName(path)) <= 255
}

func overlaps(a, b string) bool {
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
}

// holders 遍历可带入 md/dm 上的分区，只有物理盘自己的分区目录能证明直接归属。
func directRoot(roots map[string]string, d Disk, n Node, dev, partitionDev string) bool {
	if !deviceNumber.MatchString(dev) || roots[dev] != "" {
		return false
	}
	if !(n.Kind == "disk" && n.Name == d.Name || n.Kind == "partition" && partitionDev == dev) {
		return false
	}
	roots[dev] = d.Name
	return true
}

func (q MountRequest) Valid() bool {
	switch q.Action {
	case "list":
		return q == (MountRequest{Action: "list"})
	case "mount", "unmount", "enable", "disable":
		return blockPattern.MatchString(q.Device) && validTarget(q.Path) && ((q.Version == "" && !q.Confirmed) || (len(q.Version) == 64 && q.Confirmed))
	}
	return false
}
func property(data, key string) string {
	for line := range strings.SplitSeq(data, "\n") {
		if value, ok := strings.CutPrefix(line, key+"="); ok {
			return value
		}
	}
	return ""
}

type snapshot struct {
	items                []Volume
	mounts, fstab, swaps string
	partial              bool
}

func inspect(ctx context.Context, privileged bool) (snapshot, error) {
	var s snapshot
	inv, e := New("native")(ctx, true)
	if e != nil {
		return s, e
	}
	return inspectInventory(os.DirFS("/"), inv, privileged)
}

func inspectInventory(f fs.FS, inv Inventory, privileged bool) (snapshot, error) {
	var s snapshot
	s.items = []Volume{}
	s.mounts = read(f, "proc/self/mountinfo")
	s.swaps = read(f, "proc/swaps")
	tab, err := fs.ReadFile(f, "etc/fstab")
	s.fstab = string(tab)
	s.partial = inv.Partial || s.mounts == "" || err != nil || !strings.HasPrefix(s.swaps, "Filename")
	roots := map[string]string{}
	byDevice := map[string]string{}
	for _, d := range inv.Items {
		for _, n := range d.Nodes {
			if n.Kind == "logical" {
				continue
			}
			dev := read(f, "sys/class/block/"+n.Name+"/dev")
			partitionDev := ""
			if n.Kind == "partition" {
				partitionDev = read(f, "sys/block/"+d.Name+"/"+n.Name+"/dev")
			}
			if !directRoot(roots, d, n, dev, partitionDev) {
				s.partial = true
				continue
			}
			byDevice["/dev/"+n.Name] = d.Name
			data := read(f, "run/udev/data/b"+dev)
			if data == "" {
				s.partial = true
			}
			typ := property(data, "E:ID_FS_TYPE")
			if typ == "" {
				for line := range strings.SplitSeq(s.mounts, "\n") {
					fields := strings.Fields(line)
					if len(fields) > 9 && fields[2] == dev {
						typ = fields[len(fields)-3]
						break
					}
				}
			}
			if typ != "ext4" && typ != "xfs" {
				continue
			}
			v := Volume{Fingerprint: d.Fingerprint, parent: d.Name, Device: n.Name, Type: typ, id: property(data, "E:ID_FS_UUID"), dev: dev, seq: d.Sequence, Boot: "unknown"}
			v.Writable = privileged && d.Identity == "known" && d.State == "online" && len(n.Targets) == 0 && uuidPattern.MatchString(v.id) && v.seq != ""
			s.items = append(s.items, v)
		}
	}
	s.protect(roots)
	if s.mounts == "" {
		return s, os.ErrInvalid
	}
	for _, line := range strings.Split(s.swaps, "\n")[1:] {
		a := strings.Fields(line)
		if len(a) < 2 || byDevice[a[0]] == "" {
			s.partial = true
			continue
		}
		for i := range s.items {
			if s.items[i].parent == byDevice[a[0]] {
				s.items[i].Writable = false
			}
		}
	}
	for i := range s.items {
		v := &s.items[i]
		for j, w := range s.items {
			if j != i && w.id == v.id {
				v.Writable = false
			}
		}
		if privileged && err == nil {
			v.config(s.fstab)
		}
		v.Writable = v.Writable && !s.partial && (v.Boot == "none" || v.Boot == "owned") && (v.Current == "" || validTarget(v.Current))
	}
	// 清单后的 sysfs、udev 和配置读取期间可能热插拔，不能把旧标识绑定到新实例。
	changed := map[string]bool{}
	for _, d := range inv.Items {
		if !sameInstance(f, d.Name, d.Sequence) {
			changed[d.Name] = true
			s.partial = true
		}
	}
	if len(changed) > 0 {
		kept := s.items[:0]
		for _, v := range s.items {
			if !changed[v.parent] {
				v.Writable = false
				kept = append(kept, v)
			}
		}
		s.items = kept
	}
	return s, nil
}

func sameInstance(f fs.FS, name, seq string) bool {
	return seq != "" && seq != "0" && read(f, "sys/block/"+name+"/diskseq") == seq
}

// 仅开放可直接追溯到物理盘的系统布局。映射、池或根成员未知时不推断安全。
func (s *snapshot) protect(roots map[string]string) {
	system := map[string]bool{}
	found := false
	for line := range strings.SplitSeq(s.mounts, "\n") {
		a := strings.Fields(line)
		if len(a) < 10 {
			s.partial = true
			continue
		}
		dev, path := a[2], a[4]
		if path == "/" {
			found = true
			if roots[dev] == "" {
				s.partial = true
			}
		}
		if !strings.HasPrefix(path, "/mnt/") && !strings.HasPrefix(path, "/srv/") {
			if !strings.HasPrefix(dev, "0:") && roots[dev] == "" {
				s.partial = true
			}
			system[roots[dev]] = true
		}
		if strings.Contains(line, " - zfs ") || strings.Contains(line, " - btrfs ") {
			s.partial = true
		}
		for i := range s.items {
			v := &s.items[i]
			if v.dev != dev {
				continue
			}
			if v.Current != "" || a[3] != "/" || !strings.Contains(line, " - "+v.Type+" ") {
				v.Writable = false
			}
			v.Current = path
		}
	}
	for i := range s.items {
		v := &s.items[i]
		if s.partial || !found || system[v.parent] {
			v.Writable = false
		}
	}
}

func (q MountRequest) matches(v Volume) bool {
	if !v.Writable || q.Device != v.Device || v.Target != "" && v.Target != q.Path {
		return false
	}
	switch q.Action {
	case "mount":
		return v.Current == ""
	case "unmount":
		return v.Current == q.Path
	case "enable":
		return v.Boot == "none" && v.Current == ""
	case "disable":
		return v.Boot == "owned"
	}
	return false
}
func safeDir(path string) bool {
	st, e := os.Lstat(path)
	return e == nil && st.IsDir() && st.Mode().Perm()&0022 == 0 && st.Sys().(*syscall.Stat_t).Uid == 0
}
func safeParents(path string) bool {
	parent := ""
	parts := strings.Split(strings.TrimPrefix(filepath.Dir(path), "/"), "/")
	for _, part := range parts {
		parent += "/" + part
		if !safeDir(parent) {
			return false
		}
	}
	return true
}
func empty(path string) bool {
	d, e := os.Open(path)
	if e != nil {
		return false
	}
	defer d.Close()
	_, e = d.Readdirnames(1)
	return e == io.EOF
}
func (s snapshot) plan(ctx context.Context, q MountRequest) (Volume, string) {
	for _, v := range s.items {
		if !q.matches(v) {
			continue
		}
		// 取消只动已核实的单元及链接，绝不访问原目录。
		if q.Action == "disable" {
			if v.available(ctx, q.Path, s.fstab, true) && sameInstance(os.DirFS("/"), v.parent, v.seq) {
				return v, s.version(q, v, 0, 0)
			}
			return Volume{}, ""
		}
		for line := range strings.SplitSeq(s.mounts, "\n") {
			a := strings.Fields(line)
			if len(a) < 10 || overlaps(a[4], q.Path) && (a[4] != q.Path || a[2] != v.dev) {
				return Volume{}, ""
			}
		}
		if !safeParents(q.Path) || v.Current == "" && (!safeDir(q.Path) || !empty(q.Path)) {
			continue
		}
		st, e := os.Lstat(q.Path)
		if e != nil || !st.IsDir() {
			continue
		}
		src, e := filepath.EvalSymlinks(v.source())
		if e != nil || src != "/dev/"+v.Device {
			continue
		}
		var device unix.Stat_t
		if unix.Lstat(src, &device) != nil || device.Mode&unix.S_IFMT != unix.S_IFBLK || fmt.Sprintf("%d:%d", unix.Major(device.Rdev), unix.Minor(device.Rdev)) != v.dev {
			continue
		}
		if !v.available(ctx, q.Path, s.fstab, false) || !sameInstance(os.DirFS("/"), v.parent, v.seq) {
			continue
		}
		stat := st.Sys().(*syscall.Stat_t)
		return v, s.version(q, v, stat.Dev, stat.Ino)
	}
	return Volume{}, ""
}

func (s snapshot) version(q MountRequest, v Volume, dev, ino uint64) string {
	return fingerprint(fmt.Sprintf("%q %q %#v %d %d %q %q %q", q.Action, q.Path, v, dev, ino, s.mounts, s.fstab, s.swaps))
}

func Mount(ctx context.Context, q MountRequest, privileged bool) MountResult {
	if !q.Valid() || !privileged && q.Action != "list" {
		return MountResult{Code: "unsafe"}
	}
	s, e := inspect(ctx, privileged)
	if e != nil {
		return MountResult{Code: "unknown"}
	}
	out := MountResult{Code: "ok", Items: s.items}
	if q.Action == "list" {
		if s.partial || !privileged {
			out.Code = "partial"
		}
		return out
	}
	v, version := s.plan(ctx, q)
	if version == "" || ctx.Err() != nil {
		out.Code = "unsafe"
		if q.Confirmed {
			out.Code = "changed"
		}
		return out
	}
	if !q.Confirmed {
		out.Version = version
		return out
	}
	if q.Version != version {
		out.Code = "changed"
		return out
	}
	var source *os.File
	if q.Action == "mount" || q.Action == "enable" {
		source, e = os.OpenFile("/dev/"+v.Device, os.O_RDONLY|unix.O_NOFOLLOW, 0)
		if e != nil {
			out.Code = "changed"
			return out
		}
		defer source.Close()
		if ctx.Err() != nil {
			return MountResult{Code: "unknown"}
		}
		seq, probeErr := unix.IoctlGetUint64(int(source.Fd()), unix.BLKGETDISKSEQ)
		if ctx.Err() != nil {
			return MountResult{Code: "unknown"}
		}
		var pinned unix.Stat_t
		if probeErr != nil || fmt.Sprint(seq) != v.seq || unix.Fstat(int(source.Fd()), &pinned) != nil || fmt.Sprintf("%d:%d", unix.Major(pinned.Rdev), unix.Minor(pinned.Rdev)) != v.dev {
			out.Code = "changed"
			return out
		}
		// 只在确认后探测目标介质，避免列表与取消预览唤醒磁盘。
		cmd := exec.CommandContext(ctx, "/usr/sbin/blkid", "-p", "-o", "export", "/proc/self/fd/3")
		cmd.ExtraFiles = []*os.File{source}
		b, err := cmd.Output()
		if err != nil || property(string(b), "UUID") != v.id || property(string(b), "TYPE") != v.Type {
			out.Code = "changed"
			return out
		}
	}
	if ctx.Err() != nil {
		return MountResult{Code: "unknown"}
	}
	again, err := inspect(ctx, true)
	if err != nil {
		out.Code = "unknown"
		return out
	}
	if _, check := again.plan(ctx, q); check != version || ctx.Err() != nil {
		out.Items = again.items
		out.Code = "changed"
		return out
	}
	switch q.Action {
	case "mount":
		err = syscall.Mount(fmt.Sprintf("/proc/self/fd/%d", source.Fd()), q.Path, v.Type, syscall.MS_NODEV|syscall.MS_NOSUID, "")
	case "unmount":
		err = syscall.Unmount(q.Path, unix.UMOUNT_NOFOLLOW)
	default:
		err = v.persist(ctx, q)
	}
	if ctx.Err() != nil {
		return MountResult{Code: "unknown"}
	}
	verify, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	after, e := inspect(verify, true)
	if e != nil {
		return MountResult{Code: "unknown"}
	}
	return reconcile(q, v, after, err)
}
func reconcile(q MountRequest, v Volume, s snapshot, err error) MountResult {
	out := MountResult{Code: "unknown", Items: s.items}
	for _, w := range s.items {
		if w.id != v.id || w.Fingerprint != v.Fingerprint || w.seq != v.seq || w.dev != v.dev || s.partial || w.Boot == "unknown" {
			continue
		}
		if err != nil {
			if w.Current == v.Current && w.Target == v.Target && w.Boot == v.Boot {
				out.Code = "failed"
			}
			return out
		}
		switch q.Action {
		case "mount":
			v.Current = q.Path
		case "unmount":
			v.Current = ""
		case "enable":
			v.Boot = "owned"
			v.Target = q.Path
		case "disable":
			v.Boot = "none"
			v.Target = ""
		}
		if w.Current == v.Current && w.Boot == v.Boot && w.Target == v.Target {
			out.Code = "ok"
		}
	}
	return out
}
