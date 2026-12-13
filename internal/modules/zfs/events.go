package zfs

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

// 只在 Helper 内解析内核队列。禁止跟随、清空、读取历史或传入目标。
func ReadEvents(ctx context.Context) Evidence {
	const binary = "/usr/sbin/zpool"
	for _, path := range []string{binary, "/sys/module/zfs", "/dev/zfs"} {
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			return Evidence{State: "unavailable"}
		} else if err != nil {
			return Evidence{State: "failed"}
		}
	}
	cmd := exec.CommandContext(ctx, binary, "events", "-v")
	cmd.Env = []string{"LC_ALL=C", "TZ=UTC", "PATH=/usr/sbin:/usr/bin"}
	var out limitedOutput
	cmd.Stdout = &out
	if cmd.Run() != nil {
		return Evidence{State: "failed"}
	}
	return parseEvents(out.buf.String())
}

func parseEvents(raw string) Evidence {
	header, body, ok := strings.Cut(raw, "\n")
	if !ok || strings.Join(strings.Fields(header), " ") != "TIME CLASS" {
		return Evidence{State: "failed"}
	}
	out := Evidence{State: "ok"}
	// 按原生队列倒序保留最近记录，时钟回拨也不改变顺序。
	for block := range strings.SplitSeq(strings.TrimSuffix(body, "\n\n"), "\n\n") {
		if block == "" && body == "" {
			break
		}
		r, valid := parseEventReport(block)
		if !valid {
			out.State = "partial"
			continue
		}
		if r.InvalidGUID {
			out.State = "partial"
		}
		out.Items = append(out.Items, r)
	}
	if len(out.Items) == 0 && out.State == "partial" {
		out.State = "failed"
	}
	out.Items = out.Items[max(0, len(out.Items)-200):]
	slices.Reverse(out.Items)
	return out
}

func hexID(s string) uint64 {
	if !strings.HasPrefix(s, "0x") {
		return 0
	}
	n, err := strconv.ParseUint(s[2:], 16, 64)
	if err != nil {
		return 0
	}
	return n
}

func parseEventReport(block string) (EventReport, bool) {
	title, fields, ok := strings.Cut(block, "\n")
	h := strings.Fields(title)
	if !ok || len(h) != 5 {
		return EventReport{}, false
	}
	stamp, err := time.Parse("Jan 2 2006 15:04:05.000000000", strings.Join(h[:4], " "))
	if err != nil || stamp.Unix() < 0 {
		return EventReport{}, false
	}
	r := EventReport{At: stamp.UnixMilli(), Class: eventClass(h[4])}
	// 只采信顶层字段，核对标题和载荷中的时间与类别，避免混合不同事件。
	seen := map[string]bool{}
	for line := range strings.SplitSeq(strings.TrimSuffix(fields, "\n"), "\n") {
		key, v, _ := strings.Cut(line, "=")
		key = strings.TrimRight(key, " \t")
		v = strings.TrimSpace(v)
		switch key {
		case "        class":
			if v != "\""+h[4]+"\"" {
				return EventReport{}, false
			}
		case "        time":
			parts := strings.Fields(v)
			if len(parts) != 2 || parts[0] != "0x"+strconv.FormatInt(stamp.Unix(), 16) || parts[1] != "0x"+strconv.FormatInt(int64(stamp.Nanosecond()), 16) {
				return EventReport{}, false
			}
		case "        pool_guid":
			r.PoolID = hexID(v)
		case "        vdev_guid":
			r.VdevID = hexID(v)
		default:
			continue
		}
		if seen[key] {
			return EventReport{}, false
		}
		seen[key] = true
	}
	// 显式损坏的身份不能退化为无成员的池事件，仍保留可核实的时间与另一层身份。
	r.InvalidGUID = (seen["        pool_guid"] && r.PoolID == 0) || (seen["        vdev_guid"] && r.VdevID == 0)
	return r, seen["        class"] && seen["        time"]
}

func eventClass(c string) string {
	switch c {
	case "ereport.fs.zfs.io", "ereport.fs.zfs.checksum", "ereport.fs.zfs.data", "ereport.fs.zfs.pool", "ereport.fs.zfs.vdev.open_failed", "ereport.fs.zfs.vdev.corrupt_data", "ereport.fs.zfs.delay", "ereport.fs.zfs.deadman",
		"resource.fs.zfs.statechange", "resource.fs.zfs.removed", "resource.fs.zfs.autoreplace",
		"sysevent.fs.zfs.pool_create", "sysevent.fs.zfs.pool_destroy", "sysevent.fs.zfs.pool_import", "sysevent.fs.zfs.pool_export", "sysevent.fs.zfs.config_sync", "sysevent.fs.zfs.history_event", "sysevent.fs.zfs.scrub_start", "sysevent.fs.zfs.scrub_finish", "sysevent.fs.zfs.scrub_abort", "sysevent.fs.zfs.resilver_start", "sysevent.fs.zfs.resilver_finish", "sysevent.fs.zfs.vdev_remove", "sysevent.fs.zfs.vdev_add":
		return c
	}
	return "other"
}
