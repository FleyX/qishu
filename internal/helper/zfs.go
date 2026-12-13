package helper

import (
	"context"
	"encoding/json/v2"
	"io"
	"net"
	"time"

	"qishu/internal/modules/zfs"
)

const eventsFrame = "zfs events\n"

func PoolEvents(ctx context.Context) zfs.Evidence {
	unavailable := zfs.Evidence{State: "unavailable"}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return unavailable
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	c := conn.(*net.UnixConn)
	deadline, _ := ctx.Deadline()
	if c.SetDeadline(deadline) != nil || !peer(c, 0) {
		return unavailable
	}
	if _, err = io.WriteString(c, eventsFrame); err != nil || c.CloseWrite() != nil {
		return unavailable
	}
	b, err := io.ReadAll(io.LimitReader(c, frameLimit+1))
	var out zfs.Evidence
	if err != nil || len(b) > frameLimit || json.Unmarshal(b, &out) != nil || out.State == "" {
		return zfs.Evidence{State: "failed"}
	}
	return out
}

// 事件读取可能阻塞在内核。独立执行槽由原工作释放，避免占用 SMART 和挂载的执行槽。
var poolEventsSlot = make(chan struct{}, 1)

func runPoolEvents(ctx context.Context, slot chan struct{}, work func() zfs.Evidence) zfs.Evidence {
	return runDevice(ctx, slot, work, zfs.Evidence{State: "unavailable"}, zfs.Evidence{State: "failed"})
}

func servePoolEvents(c io.Writer) {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	out := runPoolEvents(ctx, poolEventsSlot, func() zfs.Evidence { return zfs.ReadEvents(ctx) })
	if b, err := json.Marshal(out); err == nil && len(b) <= frameLimit {
		c.Write(b)
	}
}
