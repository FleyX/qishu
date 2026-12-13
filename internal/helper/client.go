package helper

import (
	"context"
	"io"
	"log/slog"
	"net"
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
