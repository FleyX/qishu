package helper

import (
	"context"
	"encoding/json/v2"
	"io"
	"log/slog"
	"net"
	"qishu/internal/modules/tasks"
	"time"
)

// Available 每次重新验证对端与实际能力，不复用旧进程的结果。
func Available(ctx context.Context) bool { return probe(ctx, socket, 0) }

func probe(ctx context.Context, path string, owner uint32) bool {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", path)
	if err != nil {
		return false
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	c := conn.(*net.UnixConn)
	deadline, _ := ctx.Deadline()
	if c.SetDeadline(deadline) != nil || !peer(c, owner) {
		return false
	}
	_, err = io.WriteString(c, request)
	return err == nil && c.CloseWrite() == nil && exact(c, success)
}

func Monitor(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	var last bool
	for first := true; ; first = false {
		available := Available(ctx)
		if ctx.Err() != nil {
			return
		}
		if first || last != available {
			slog.Info("helper diagnostic", "available", available)
			last = available
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

const taskTimeout = 20 * time.Second
const frameLimit = 256 << 10

type taskFrame struct {
	Request  tasks.Request `json:"request"`
	Deadline time.Time     `json:"deadline"`
}

func Task(ctx context.Context, q tasks.Request) tasks.Result {
	unavailable := tasks.Result{Code: "unavailable"}
	conn, e := (&net.Dialer{Timeout: timeout}).DialContext(ctx, "unix", socket)
	if e != nil {
		return unavailable
	}
	defer conn.Close()
	c := conn.(*net.UnixConn)
	if !peer(c, 0) || c.SetDeadline(time.Now().Add(38*time.Second)) != nil {
		return unavailable
	}
	deadline := time.Now().Add(taskTimeout)
	if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
		deadline = limit
	}
	body, e := json.Marshal(taskFrame{q, deadline})
	if e != nil || len(body) > frameLimit {
		return unavailable
	}
	if q.Action == "save" || q.Action == "import" || q.ControlChange() {
		unavailable.Code = "unknown"
	}
	if _, e = c.Write(body); e != nil || c.CloseWrite() != nil {
		return unavailable
	}
	b, e := io.ReadAll(io.LimitReader(c, frameLimit+1))
	var r tasks.Result
	if e != nil || len(b) > frameLimit || json.Unmarshal(b, &r) != nil || r.Code == "" {
		return unavailable
	}
	return r
}
