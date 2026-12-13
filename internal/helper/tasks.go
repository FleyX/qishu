package helper

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"strings"
	"time"

	"qishu/internal/modules/tasks"
)

func Evidence(ctx context.Context, timer, id string) (tasks.Evidence, error) {
	var out tasks.Evidence
	if !tasks.Valid(timer, id) {
		return out, tasks.ErrTarget
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return out, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	c := conn.(*net.UnixConn)
	deadline, _ := ctx.Deadline()
	if c.SetDeadline(deadline) != nil || !peer(c, 0) {
		return out, io.ErrUnexpectedEOF
	}
	if _, err = io.WriteString(c, "task "+timer+" "+id+"\n"); err != nil {
		return out, err
	}
	if err = c.CloseWrite(); err != nil {
		return out, err
	}
	err = json.NewDecoder(io.LimitReader(c, 1<<20)).Decode(&out)
	return out, err
}

func serveEvidence(c io.Writer, frame string) {
	fields := strings.Split(strings.TrimSuffix(frame, "\n"), " ")
	if len(fields) != 3 || fields[0] != "task" || !strings.HasSuffix(frame, "\n") || !tasks.Valid(fields[1], fields[2]) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	if out, err := tasks.ReadEvidence(ctx, fields[1], fields[2]); err == nil {
		json.NewEncoder(c).Encode(out)
	}
}
