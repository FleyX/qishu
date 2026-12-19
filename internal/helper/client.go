package helper

import (
	"context"
	"encoding/json/v2"
	"io"
	"log/slog"
	"net"
	"qishu/internal/modules/directories"
	"qishu/internal/modules/disks"
	"qishu/internal/modules/identities"
	"qishu/internal/modules/packages"
	"qishu/internal/modules/power"
	"qishu/internal/modules/processes"
	"qishu/internal/modules/remotes"
	"qishu/internal/modules/services"
	"qishu/internal/modules/shares"
	"qishu/internal/modules/tasks"
	"qishu/internal/modules/zfs"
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

type datasetFrame struct {
	Owner  string     `json:"owner"`
	Change zfs.Change `json:"change"`
}

func Properties(ctx context.Context, q zfs.Change, owner string) zfs.Report {
	return exchange(ctx, taskFrame{Dataset: &datasetFrame{owner, q}}, zfs.Report{Code: "unavailable"}, q.Confirmed, func(r *zfs.Report) *string { return &r.Code })
}

type volumeFrame struct {
	Owner string            `json:"owner"`
	Query zfs.VolumeRequest `json:"query"`
}

func Volume(ctx context.Context, q zfs.VolumeRequest, owner string) zfs.VolumeResult {
	return exchange(ctx, taskFrame{Volume: &volumeFrame{owner, q}}, zfs.VolumeResult{Code: "unavailable"}, q.Confirmed, func(r *zfs.VolumeResult) *string { return &r.Code })
}

type remoteFrame struct {
	Owner string          `json:"owner"`
	Query remotes.Request `json:"query"`
}

func Remote(ctx context.Context, q remotes.Request, owner string) remotes.Result {
	return exchange(ctx, taskFrame{Remote: &remoteFrame{owner, q}}, remotes.Result{Code: "unavailable"}, q.Confirmed, func(r *remotes.Result) *string { return &r.Code })
}

func Power(ctx context.Context, f power.Frame) power.Result {
	return exchange(ctx, taskFrame{Power: &f}, power.Result{Code: "unavailable"}, f.Query.Confirmed, func(r *power.Result) *string { return &r.Code })
}

func Identities(ctx context.Context, f identities.Frame) identities.Result {
	return exchange(ctx, taskFrame{Identity: &f}, identities.Result{Code: "unavailable"}, f.Query.Ticket != "", func(r *identities.Result) *string { return &r.Code })
}

type shareFrame struct {
	Private string         `json:"private,omitempty"`
	Owner   string         `json:"owner"`
	Query   shares.Request `json:"query"`
}

func Share(ctx context.Context, q shares.Request, private, owner string) shares.Result {
	return exchange(ctx, taskFrame{Share: &shareFrame{private, owner, q}}, shares.Result{Code: "unavailable"}, q.Confirmed, func(r *shares.Result) *string { return &r.Code })
}

func Directories(ctx context.Context, f directories.Frame) directories.Result {
	return exchange(ctx, taskFrame{Directory: &f}, directories.Result{Code: "unavailable"}, f.Query.Confirmed && f.Query.Action != "search", func(r *directories.Result) *string { return &r.Code })
}

type taskFrame struct {
	Package        *packages.Frame      `json:"package,omitempty"`
	Share          *shareFrame          `json:"share,omitempty"`
	Directory      *directories.Frame   `json:"directory,omitempty"`
	Process        *processes.Frame     `json:"process,omitempty"`
	Service        *services.Frame      `json:"service,omitempty"`
	Power          *power.Frame         `json:"power,omitempty"`
	Identity       *identities.Frame    `json:"identity,omitempty"`
	Remote         *remoteFrame         `json:"remote,omitempty"`
	Transfer       *transferFrame       `json:"transfer,omitempty"`
	KeyChange      *keyChangeFrame      `json:"keyChange,omitempty"`
	PoolCreation   *poolCreationFrame   `json:"poolCreation,omitempty"`
	Initialization *initializationFrame `json:"initialization,omitempty"`
	Replacement    *replacementFrame    `json:"replacement,omitempty"`
	Volume         *volumeFrame         `json:"volume,omitempty"`
	Dataset        *datasetFrame        `json:"dataset,omitempty"`
	Restore        *zfs.RestoreFrame    `json:"restore,omitempty"`
	Snapshot       *zfs.SnapshotFrame   `json:"snapshot,omitempty"`
	Delete         *zfs.DeleteFrame     `json:"delete,omitempty"`
	Mount          *disks.MountRequest  `json:"mount,omitempty"`
	Request        *tasks.Request       `json:"request"`
	Deadline       time.Time            `json:"deadline"`
}

func Task(ctx context.Context, q tasks.Request) tasks.Result {
	return exchange(ctx, taskFrame{Request: &q}, tasks.Result{Code: "unavailable"}, q.Action == "applyCredential" || q.Action == "saveSmart" || q.Action == "saveSchedule" || q.ReplicaChange() || q.ScrubChange() || q.Action == "save" || q.Action == "import" || q.ControlChange(), func(r *tasks.Result) *string { return &r.Code })
}
func Mount(ctx context.Context, q disks.MountRequest) disks.MountResult {
	return exchange(ctx, taskFrame{Mount: &q}, disks.MountResult{Code: "unavailable"}, q.Confirmed, func(r *disks.MountResult) *string { return &r.Code })
}
func (f taskFrame) timeout() time.Duration {
	if f.Directory != nil && f.Directory.Query.Transfer() {
		return 30 * time.Minute
	}
	return taskTimeout
}
func exchange[T any](ctx context.Context, frame taskFrame, unavailable T, change bool, code func(*T) *string) T {
	return exchangeWithApproval(ctx, frame, unavailable, change, code, nil)
}

func exchangeWithApproval[T any](ctx context.Context, frame taskFrame, unavailable T, change bool, code func(*T) *string, approve func(context.Context) time.Time) T {
	conn, e := (&net.Dialer{Timeout: timeout}).DialContext(ctx, "unix", socket)
	if e != nil {
		return unavailable
	}
	defer conn.Close()
	c := conn.(*net.UnixConn)
	if !peer(c, 0) || c.SetDeadline(time.Now().Add(frame.timeout()+18*time.Second)) != nil {
		return unavailable
	}
	if frame.Directory != nil && (frame.Directory.Query.Action == "search" || frame.Directory.Query.Transfer()) {
		stop := context.AfterFunc(ctx, func() { conn.Close() })
		defer stop()
	}
	deadline := time.Now().Add(frame.timeout())
	if limit, ok := ctx.Deadline(); ok && limit.Before(deadline) {
		deadline = limit
	}
	frame.Deadline = deadline
	body, e := json.Marshal(frame)
	if e != nil || len(body) > frameLimit {
		return unavailable
	}
	if change {
		*code(&unavailable) = "unknown"
	}
	if approve != nil {
		stop := context.AfterFunc(ctx, func() { c.Close() })
		defer stop()
		body = poolConfirmation(body)
	}
	if _, e = c.Write(body); e != nil || (approve == nil && c.CloseWrite() != nil) {
		return unavailable
	}
	var reader io.Reader = c
	if approve != nil {
		ctx, cancel := context.WithDeadline(ctx, deadline)
		defer cancel()
		reader = answerPoolChallenge(ctx, c, approve)
		if reader == nil {
			return unavailable
		}
	}
	b, e := io.ReadAll(io.LimitReader(reader, frameLimit+1))
	var r T
	if e != nil || len(b) > frameLimit || json.Unmarshal(b, &r) != nil || *code(&r) == "" {
		return unavailable
	}
	return r
}

func DeleteDataset(ctx context.Context, q zfs.DeleteFrame) zfs.DeleteResult {
	return exchange(ctx, taskFrame{Delete: &q}, zfs.DeleteResult{Code: "unavailable"}, q.Confirmed, func(r *zfs.DeleteResult) *string { return &r.Code })
}

func CreateSnapshot(ctx context.Context, q zfs.SnapshotFrame) zfs.SnapshotResult {
	return exchange(ctx, taskFrame{Snapshot: &q}, zfs.SnapshotResult{Code: "unavailable"}, q.Confirmed, func(r *zfs.SnapshotResult) *string { return &r.Code })
}

func Restore(ctx context.Context, q zfs.RestoreFrame) zfs.RestoreResult {
	return exchange(ctx, taskFrame{Restore: &q}, zfs.RestoreResult{Code: "unavailable"}, q.Confirmed, func(r *zfs.RestoreResult) *string { return &r.Code })
}

func Services(ctx context.Context, f services.Frame) services.Result {
	return exchange(ctx, taskFrame{Service: &f}, services.Result{Code: "unavailable"}, f.Query.Confirmed, func(r *services.Result) *string { return &r.Code })
}

func Processes(ctx context.Context, f processes.Frame) processes.Result {
	return exchange(ctx, taskFrame{Process: &f}, processes.Result{Code: "unavailable"}, f.Query.Confirmed, func(r *processes.Result) *string { return &r.Code })
}

func Packages(ctx context.Context, f packages.Frame) packages.Result {
	return exchange(ctx, taskFrame{Package: &f}, packages.Result{Code: "unavailable"}, f.Action == "upgrade", func(r *packages.Result) *string { return &r.Code })
}
