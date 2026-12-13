package helper

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"strings"
	"time"

	"qishu/internal/modules/remotes"
	"qishu/internal/modules/tasks"
)

func Evidence(ctx context.Context, timer, id string) (tasks.Evidence, error) {
	var out tasks.Evidence
	if !tasks.Valid(timer, id) {
		return out, tasks.ErrTarget
	}
	err := readEvidence(ctx, "task "+timer+" "+id+"\n", &out)
	return out, err
}

const replicaFrame = "task replica-failures\n"

func ReplicaFailures(ctx context.Context) ([]tasks.Evidence, error) {
	var out []tasks.Evidence
	err := readEvidence(ctx, replicaFrame, &out)
	return out, err
}

const evidenceLimit = 1 << 20

func readEvidence(ctx context.Context, frame string, out any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", socket)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	c := conn.(*net.UnixConn)
	deadline, _ := ctx.Deadline()
	if c.SetDeadline(deadline) != nil || !peer(c, 0) {
		return io.ErrUnexpectedEOF
	}
	if _, err = io.WriteString(c, frame); err != nil {
		return err
	}
	if err = c.CloseWrite(); err != nil {
		return err
	}
	err = json.NewDecoder(io.LimitReader(c, evidenceLimit)).Decode(out)
	return err
}

func serveEvidence(c io.Writer, frame string) {
	if frame == protectionFrame {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()
		json.NewEncoder(c).Encode(tasks.ReadProtection(ctx, remotes.CloudSchedule).Bounded(evidenceLimit))
		return
	}
	if frame == replicaFrame {
		ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
		defer cancel()
		if out, err := tasks.ReplicaFailures(ctx); err == nil {
			json.NewEncoder(c).Encode(out)
		}
		return
	}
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

const protectionFrame = "task protection\n"

func Protection(ctx context.Context) (tasks.ProtectionEvidence, error) {
	var out tasks.ProtectionEvidence
	err := readEvidence(ctx, protectionFrame, &out)
	return out, err
}
