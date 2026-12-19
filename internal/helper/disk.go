package helper

import (
	"context"
	"encoding/json/v2"
	"io"
	"net"
	"os/user"
	"strconv"
	"time"

	"qishu/internal/modules/disks"
)

type diskFrame struct {
	Check    disks.Check `json:"check"`
	Owner    string      `json:"owner"`
	Deadline time.Time   `json:"deadline"`
}

var grants = disks.Grants{}
var diskSlot = make(chan struct{}, 1)

func runDisk(ctx context.Context, slot chan struct{}, work func() disks.Result) disks.Result {
	return runDevice(ctx, slot, work, disks.Result{Code: "unavailable"}, disks.Result{Code: "unknown"})
}
func runMount(ctx context.Context, slot chan struct{}, work func() disks.MountResult) disks.MountResult {
	return runDevice(ctx, slot, work, disks.MountResult{Code: "unavailable"}, disks.MountResult{Code: "unknown"})
}

// 内核调用可能无法取消。超时只释放主循环，检测与挂载共用的执行槽必须由原工作释放。
func runDevice[T any](ctx context.Context, slot chan struct{}, work func() T, busy, unknown T) T {
	if ctx.Err() != nil {
		return unknown
	}
	select {
	case slot <- struct{}{}:
	default:
		return busy
	}
	done := make(chan T, 1)
	go func() {
		r := unknown
		if ctx.Err() == nil {
			r = work()
		}
		<-slot
		done <- r
	}()
	select {
	case r := <-done:
		if ctx.Err() == nil {
			return r
		}
	case <-ctx.Done():
	}
	return unknown
}

func parseDisk(b []byte, now time.Time) (diskFrame, bool) {
	var f diskFrame
	if json.Unmarshal(b, &f, json.RejectUnknownMembers(true)) != nil || !f.Check.Valid() || !f.Deadline.After(now) || f.Deadline.Sub(now) > taskTimeout {
		return diskFrame{}, false
	}
	return f, true
}

func (e endpoint) currentWeb() bool {
	web, err := user.Lookup("qishu")
	return err == nil && web.Uid == strconv.FormatUint(uint64(e.caller), 10) && web.Gid == strconv.FormatUint(uint64(e.group), 10)
}
func (e endpoint) serveDisk(c *net.UnixConn, b []byte) {
	frame, ok := parseDisk(b, time.Now())
	if !ok || e.owner != 0 || !e.currentWeb() {
		return
	}
	ctx, cancel := context.WithDeadline(context.Background(), frame.Deadline)
	defer cancel()
	if c.SetDeadline(frame.Deadline.Add(time.Second)) != nil {
		return
	}
	reply, _ := json.Marshal(runDisk(ctx, diskSlot, func() disks.Result { return grants.Run(ctx, frame.Check, frame.Owner) }))
	c.Write(reply)
}
func Disk(ctx context.Context, q disks.Check, owner string) disks.Result {
	fail := disks.Result{Code: "unavailable"}
	conn, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, "unix", socket)
	if err != nil {
		return fail
	}
	defer conn.Close()
	c := conn.(*net.UnixConn)
	ctx, cancel := context.WithTimeout(ctx, taskTimeout)
	defer cancel()
	deadline, _ := ctx.Deadline()
	if !peer(c, 0) || c.SetDeadline(deadline.Add(2*time.Second)) != nil {
		return fail
	}
	body, err := json.Marshal(diskFrame{q, owner, deadline})
	if err != nil || len(body) > 1019 || ctx.Err() != nil {
		return fail
	}
	if q.Confirmed {
		fail.Code = "unknown"
	}
	if _, err = c.Write(append([]byte("disk "), body...)); err != nil || c.CloseWrite() != nil {
		return fail
	}
	b, err := io.ReadAll(io.LimitReader(c, 1025))
	var result disks.Result
	if err != nil || len(b) > 1024 || json.Unmarshal(b, &result) != nil || result.Code == "" {
		return fail
	}
	return result
}

const historyFrame = "disk history\n"

func SmartHistory(ctx context.Context) (disks.TestHistory, error) {
	var out disks.TestHistory
	err := readEvidence(ctx, historyFrame, &out)
	return out, err
}
