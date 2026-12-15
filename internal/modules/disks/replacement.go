package disks

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

var replacementID = regexp.MustCompile(`^[a-zA-Z0-9_.:+-]{1,200}$`)

// 只向 zpool 交付内核 WWID 对应的稳定链接，不能退回可能被复用的盘名。
func ReplacementPath(d Disk) string {
	if d.Identity != "known" || d.State != "online" || d.Sequence == "" || d.Capacity == nil || len(d.Nodes) != 1 {
		return ""
	}
	n := d.Nodes[0]
	if n.Kind != "disk" || n.Name != d.Name || len(n.Targets) != 0 || n.Mounts == nil || len(*n.Mounts) != 0 {
		return ""
	}
	return stablePath(d)
}

func stablePath(d Disk) string {
	f := os.DirFS("/")
	base := "sys/block/" + d.Name + "/"
	id := read(f, base+"device/wwid")
	path := "/dev/disk/by-id/wwn-0x" + strings.TrimPrefix(id, "naa.")
	if strings.HasPrefix(d.Name, "nvme") {
		id = read(f, base+"wwid")
		path = "/dev/disk/by-id/nvme-" + id
	}
	if !replacementID.MatchString(id) || read(f, base+"ro") != "0" {
		return ""
	}
	link, e := os.Readlink(path)
	if e != nil || link != "../../"+d.Name || fingerprint(id) != d.Fingerprint || !sameInstance(f, d.Name, d.Sequence) {
		return ""
	}
	return path
}

// 必须在用户允许唤醒后调用。只读独占打开，签名扫描固定在复核过的设备实例。
func Blank(ctx context.Context, d Disk, path string) bool {
	if path == "" || ReplacementPath(d) != path || ctx.Err() != nil || !unclaimed(d.Name) {
		return false
	}
	fd, e := unix.Open("/dev/"+d.Name, unix.O_RDONLY|unix.O_EXCL|unix.O_NONBLOCK|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if e != nil {
		return false
	}
	f := os.NewFile(uintptr(fd), "target")
	defer f.Close()
	var st unix.Stat_t
	if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFBLK || fmt.Sprintf("%d:%d", unix.Major(st.Rdev), unix.Minor(st.Rdev)) != read(os.DirFS("/"), "sys/block/"+d.Name+"/dev") {
		return false
	}
	seq, e := unix.IoctlGetUint64(fd, unix.BLKGETDISKSEQ)
	if e != nil || strconv.FormatUint(seq, 10) != d.Sequence {
		return false
	}
	cmd := exec.CommandContext(ctx, "/usr/sbin/wipefs", "--no-act", "--json", "--output", "TYPE", "/proc/self/fd/3")
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin"}
	cmd.ExtraFiles = []*os.File{f}
	var warnings warningFlag
	cmd.Stderr = &warnings
	pipe, e := cmd.StdoutPipe()
	if e != nil || cmd.Start() != nil {
		return false
	}
	b, e := io.ReadAll(io.LimitReader(pipe, 4097))
	pipe.Close()
	wait := cmd.Wait()
	return e == nil && wait == nil && signatureFree(b, warnings) && ReplacementPath(d) == path
}

// 只保留诊断是否出现。即使工具返回零，读取告警也代表签名检查不完整。
type warningFlag bool

func (w *warningFlag) Write(b []byte) (int, error) {
	if len(b) > 0 {
		*w = true
	}
	return len(b), nil
}
func signatureFree(b []byte, warnings warningFlag) bool {
	var out struct {
		Signatures []any `json:"signatures"`
	}
	return !bool(warnings) && len(b) <= 4096 && json.Unmarshal(b, &out, json.RejectUnknownMembers(true)) == nil && out.Signatures != nil && len(out.Signatures) == 0
}

var blockName = regexp.MustCompile(`^((sd|vd|xvd)[a-z]+[0-9]*|(nvme[0-9]+n[0-9]+|mmcblk[0-9]+)(p[0-9]+)?)$`)
var diskAlias = regexp.MustCompile(`^/dev/disk/by-(id|uuid|partuuid|label|partlabel|path)/[a-zA-Z0-9_:+-][a-zA-Z0-9_.:+-]*$`)

// 只解析一次标准 udev 链接，最终节点用 Lstat 检查，拒绝二次跳转。
func fstabDevice(src string, link func(string) (string, error)) string {
	if filepath.Clean(src) != src {
		return ""
	}
	if diskAlias.MatchString(src) {
		dst, e := link(src)
		if e != nil || dst != "../../"+filepath.Base(dst) {
			return ""
		}
		src = "/dev/" + filepath.Base(dst)
	}
	if !strings.HasPrefix(src, "/dev/") || !blockName.MatchString(strings.TrimPrefix(src, "/dev/")) {
		return ""
	}
	return src
}

func deviceLink(path string) (string, error) {
	for _, dir := range []string{"/dev/disk", filepath.Dir(path)} {
		st, e := os.Lstat(dir)
		if e != nil || !st.IsDir() {
			return "", os.ErrInvalid
		}
	}
	return os.Readlink(path)
}

var opticalDrive = regexp.MustCompile(`^/dev/sr(0|[1-9][0-9]*)$`)

// Debian 安装后可能保留按需挂载的光驱项。仅在节点本身不存在时排除，
// 避免把指向目标盘或已断开的符号链接当作缺席光驱。
func absentOpticalDrive(fields []string, lstat func(string, *unix.Stat_t) error) bool {
	if len(fields) != 6 || !opticalDrive.MatchString(fields[0]) || fields[2] != "udf,iso9660" ||
		fields[3] != "user,noauto" || fields[4] != "0" || fields[5] != "0" {
		return false
	}
	var st unix.Stat_t
	return lstat(fields[0], &st) == unix.ENOENT
}

// 独占打开不能排除其他进程以普通方式持有裸盘。只比较块设备号，不读取句柄内容。
func unclaimed(name string) bool { return availableDevice(name, -1, false) }
func availableDevice(name string, held int, strictFstab bool) bool {
	var device unix.Stat_t
	if unix.Lstat("/dev/"+name, &device) != nil || device.Mode&unix.S_IFMT != unix.S_IFBLK {
		return false
	}
	tab, e := os.ReadFile("/etc/fstab")
	if e != nil {
		return false
	}
	for line := range strings.SplitSeq(string(tab), "\n") {
		a := strings.Fields(strings.SplitN(line, "#", 2)[0])
		if strictFstab && len(a) > 0 {
			for _, k := range []string{"UUID", "LABEL", "PARTUUID", "PARTLABEL"} {
				if value, ok := strings.CutPrefix(a[0], k+"="); ok {
					a[0] = "/dev/disk/by-" + strings.ToLower(k) + "/" + value
				}
			}
			if !strings.HasPrefix(a[0], "/dev/") {
				return false
			}
		}
		if len(a) == 0 || !strings.HasPrefix(a[0], "/dev/") && !strings.HasPrefix(filepath.Clean(a[0]), "/dev/") {
			continue
		}
		if absentOpticalDrive(a, unix.Lstat) {
			continue
		}
		var st unix.Stat_t
		src := fstabDevice(a[0], deviceLink)
		if src == "" || unix.Lstat(src, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFBLK || st.Rdev == device.Rdev {
			return false
		}
	}
	procs, e := os.ReadDir("/proc")
	if e != nil {
		return false
	}
	for _, p := range procs {
		if _, e := strconv.Atoi(p.Name()); e != nil {
			continue
		}
		base := "/proc/" + p.Name() + "/fd/"
		fds, e := os.ReadDir(base)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return false
		}
		for _, fd := range fds {
			if p.Name() == strconv.Itoa(os.Getpid()) && fd.Name() == strconv.Itoa(held) {
				continue
			}
			var st unix.Stat_t
			e := unix.Stat(base+fd.Name(), &st)
			if os.IsNotExist(e) {
				continue
			}
			if e != nil || st.Mode&unix.S_IFMT == unix.S_IFBLK && st.Rdev == device.Rdev {
				return false
			}
		}
	}
	return true
}
