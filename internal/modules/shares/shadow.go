package shares

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

type ShadowCheck struct {
	State   string `json:"state"`
	Format  string `json:"format,omitempty"`
	Count   int    `json:"count"`
	Skipped int    `json:"skipped"`
}

var (
	shadowName   = regexp.MustCompile(`^(|detect|utc|auto-[0-9a-f]{16})$`)
	shadowSource = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:-]*(/[A-Za-z0-9_.:-]+)*$`)
	shadowDate   = regexp.MustCompile(`^(?:(auto-[0-9a-f]{16})-)?([0-9]{8}-[0-9]{6})$`)
)

func (s Share) shadowOptions() [][2]string {
	if s.Shadow == "" {
		return nil
	}
	format := "%Y%m%d-%H%M%S"
	if s.Shadow != "utc" {
		format = s.Shadow + "-" + format
	}
	return [][2]string{
		{"vfs objects", "shadow_copy2"},
		{"shadow:snapdir", ".zfs/snapshot"},
		{"shadow:mountpoint", s.Path},
		{"shadow:format", format},
		{"shadow:localtime", "no"},
	}
}

// 只接受数据集根，子目录不能把父数据集的历史树作为共享根。
func shadowDataset(info, path string) string {
	var found string
	for line := range strings.Lines(info) {
		f := strings.Fields(line)
		if len(f) < 10 || f[4] != path {
			continue
		}
		if found != "" || f[3] != "/" || f[len(f)-3] != "zfs" || !shadowSource.MatchString(f[len(f)-2]) {
			return ""
		}
		found = f[len(f)-2]
	}
	return found
}

func shadowNames(data, dataset, requested string) (ShadowCheck, []string) {
	report := ShadowCheck{State: "empty"}
	var names []string
	for line := range strings.Lines(data) {
		f := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
		if len(f) != 2 || !strings.HasPrefix(f[0], dataset+"@") {
			return ShadowCheck{State: "unreadable"}, nil
		}
		if id, err := strconv.ParseUint(f[1], 10, 64); err != nil || id == 0 {
			return ShadowCheck{State: "unreadable"}, nil
		}
		short := strings.TrimPrefix(f[0], dataset+"@")
		m := shadowDate.FindStringSubmatch(short)
		report.Skipped++
		if m == nil {
			continue
		}
		if _, err := time.Parse("20060102-150405", m[2]); err != nil || m[2][:4] < "1970" {
			continue
		}
		family := m[1]
		if family == "" {
			family = "utc"
		}
		if requested != "detect" && requested != family {
			continue
		}
		if report.Format != "" && report.Format != family {
			return ShadowCheck{State: "ambiguous"}, nil
		}
		report.Format = family
		report.Count++
		report.Skipped--
		names = append(names, short)
	}
	if report.Count > 0 {
		report.State = "ready"
	} else if report.Skipped > 0 {
		report.State = "naming"
	}
	return report, names
}

func (h host) shadow(ctx context.Context, s Share) (ShadowCheck, string) {
	fail := func(state string) (ShadowCheck, string) { return ShadowCheck{State: state}, "" }
	info, err := os.ReadFile(h.path("/proc/self/mountinfo"))
	if err != nil {
		return fail("unreadable")
	}
	dataset := shadowDataset(string(info), s.Path)
	if dataset == "" {
		return fail("dataset")
	}
	data, err := h.run(ctx, "zfs", "list", "-H", "-p", "-d", "1", "-t", "snapshot", "-o", "name,guid", dataset)
	if err != nil {
		return fail("unreadable")
	}
	report, names := shadowNames(data, dataset, s.Shadow)
	if report.State != "ready" {
		return report, ""
	}
	build, err := h.run(ctx, "smbd", "-b")
	if err != nil {
		return fail("module")
	}
	var module os.FileInfo
	for line := range strings.Lines(build) {
		if dir, ok := strings.CutPrefix(strings.TrimSpace(line), "MODULESDIR: "); ok && strings.HasPrefix(dir, "/usr/lib/") {
			module, err = h.safe(h.path(filepath.Join(dir, "vfs/shadow_copy2.so")), false)
			break
		}
	}
	if err != nil || module == nil {
		return fail("module")
	}
	// 读取目录条目比逐一挂载全部快照开销小。抽查最后一个兼容版本的原生只读挂载。
	dir := filepath.Join(s.Path, ".zfs/snapshot")
	fd, err := unix.Openat2(unix.AT_FDCWD, dir, &unix.OpenHow{Flags: unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return fail("access")
	}
	root := os.NewFile(uintptr(fd), dir)
	defer root.Close()
	entries, err := root.Readdirnames(strings.Count(data, "\n") + 1)
	if err != nil || ctx.Err() != nil || len(entries) != strings.Count(data, "\n") {
		return fail("access")
	}
	visible := make(map[string]bool, len(entries))
	for _, entry := range entries {
		visible[entry] = true
	}
	for _, name := range names {
		if !visible[name] {
			return fail("access")
		}
	}
	name := names[len(names)-1]
	snap, err := unix.Openat2(fd, name, &unix.OpenHow{Flags: unix.O_DIRECTORY | unix.O_CLOEXEC, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return fail("access")
	}
	defer unix.Close(snap)
	const zfsMagic = 0x2fc12fc1
	var fs unix.Statfs_t
	if unix.Fstatfs(snap, &fs) != nil || fs.Type != zfsMagic || fs.Flags&unix.ST_RDONLY == 0 {
		return fail("access")
	}
	return report, fmt.Sprintf("%s:%d:%d", data, module.Size(), module.ModTime().UnixNano())
}
