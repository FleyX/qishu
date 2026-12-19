package helper

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"golang.org/x/sys/unix"
	"io"
	"net"
	"os"
	"os/user"
	"path/filepath"
	"qishu/internal/config"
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
	"strconv"
	"syscall"
	"time"
)

const (
	socket  = "/run/qishu/helper.sock"
	request = "diagnose helper.sock\n"
	success = "helper.sock ok\n"
	timeout = 2 * time.Second
)

type endpoint struct {
	observe              bool
	path                 string
	owner, group, caller uint32
}

func Run(ctx context.Context) error {
	if os.Getuid() != 0 || os.Geteuid() != 0 {
		return errors.New("Helper 须以 root 直接运行")
	}
	account, err := user.Lookup("qishu")
	if err != nil {
		return err
	}
	uid, err := strconv.ParseUint(account.Uid, 10, 32)
	if err != nil || uid == 0 || os.Getegid() == 0 || account.Gid != strconv.Itoa(os.Getegid()) {
		return errors.New("请使用独立 qishu 普通账户，Helper 的有效组须为其非 root 主组")
	}
	info, err := os.Lstat("/run")
	if err != nil || !info.IsDir() || info.Mode()&0022 != 0 || info.Sys().(*syscall.Stat_t).Uid != 0 {
		return errors.New("请检查 /run 的属主和权限")
	}
	e := endpoint{config.ObservationOnly(), socket, 0, uint32(os.Getegid()), uint32(uid)}
	l, err := e.listen()
	if err != nil {
		return err
	}
	return e.serve(ctx, l)
}

func (e endpoint) matches(path string, mode os.FileMode) bool {
	info, err := os.Lstat(path)
	if err != nil || info.Mode() != mode {
		return false
	}
	st := info.Sys().(*syscall.Stat_t)
	return st.Uid == e.owner && st.Gid == e.group
}

func (e endpoint) safeDir() bool {
	dir := filepath.Dir(e.path)
	if !e.matches(dir, os.ModeDir|0710) {
		return false
	}
	for _, attr := range []string{"system.posix_acl_access", "system.posix_acl_default"} {
		_, err := syscall.Getxattr(dir, attr, nil)
		if err != syscall.ENODATA && err != syscall.ENOTSUP {
			return false
		}
	}
	return true
}

func (e endpoint) listen() (*net.UnixListener, error) {
	if !e.safeDir() {
		return nil, errors.New("请检查 /run/qishu 为 root:qishu 0710 独立目录且无扩展 ACL")
	}
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: e.path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(e.path, 0660); err != nil || !e.matches(e.path, os.ModeSocket|0660) {
		l.Close()
		return nil, errors.New("无法确认 Helper 套接字权限")
	}
	return l, nil
}

func (e endpoint) serve(ctx context.Context, l *net.UnixListener) error {
	defer l.Close()
	stop := context.AfterFunc(ctx, func() { l.Close() })
	defer stop()
	for {
		c, err := l.AcceptUnix()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		// 单次只处理一个有界请求，避免慢连接耗尽文件描述符。
		if e.dispatch(ctx, c) {
			continue
		}
		c.Close()
	}
}

func (e endpoint) dispatch(ctx context.Context, c *net.UnixConn) (owned bool) {
	if c.SetDeadline(time.Now().Add(timeout)) != nil || !peer(c, e.caller) {
		return
	}
	kind, body, err := readFrame(c)
	if err != nil || !e.safeDir() || !e.matches(e.path, os.ModeSocket|0660) {
		return
	}
	// 只允许明确列出的只读帧。已有 Helper 在切换时也不得接受新的写入。
	if e.observe || (e.path == socket && config.ObservationOnly()) {
		if !observationFrame(kind, body) {
			return
		}
	}
	switch kind {
	case "transfer":
		return e.startTransfer(ctx, c, body)
	case "smartHistory":
		if e.owner == 0 && e.currentWeb() {
			if b, err := json.Marshal(disks.History()); err == nil && len(b) <= evidenceLimit {
				c.Write(b)
			}
		}
	case "listeners":
		if e.owner == 0 && e.currentWeb() {
			serveListeners(c)
		}
	case "diagnose":
		io.WriteString(c, success)
	case "poolEvents":
		servePoolEvents(c)
	case "journal":
		if e.owner == 0 && e.currentWeb() {
			serveJournal(c, body)
		}
	case "task":
		if string(body) == protectionFrame && (e.owner != 0 || !e.currentWeb()) {
			return
		}
		serveEvidence(c, string(body))
	case "disk":
		e.serveDisk(c, body)
	case "editor", "poolConfirm":
		e.serveEditor(c, body, kind == "poolConfirm")
	}
	return false
}

func decodeEditor(body []byte, now time.Time) (taskFrame, bool) {
	var f taskFrame
	if len(body) > frameLimit || json.Unmarshal(body, &f, json.RejectUnknownMembers(true)) != nil || !f.validAt(now) {
		return taskFrame{}, false
	}
	// 多类操作共享一帧，先排除混合请求，避免按分支顺序静默忽略其余操作。
	count := 0
	for _, present := range []bool{f.Package != nil, f.Process != nil, f.Service != nil, f.Power != nil, f.Directory != nil, f.Identity != nil, f.Share != nil, f.Remote != nil, f.Transfer != nil, f.KeyChange != nil, f.PoolCreation != nil, f.Initialization != nil, f.Replacement != nil, f.Dataset != nil, f.Volume != nil, f.Snapshot != nil, f.Restore != nil, f.Delete != nil, f.Mount != nil, f.Request != nil} {
		if present {
			count++
		}
	}
	if count != 1 {
		return taskFrame{}, false
	}
	switch {
	case f.Process != nil:
		return f, f.Process.Valid()
	case f.Package != nil:
		return f, f.Package.Valid()
	case f.Service != nil:
		return f, f.Service.Valid()
	case f.Power != nil:
		return f, f.Power.Valid()
	case f.Directory != nil:
		return f, f.Directory.Valid()
	case f.Identity != nil:
		return f, f.Identity.Valid()
	case f.Share != nil:
		return f, len(f.Share.Owner) == 64 && f.Share.Query.Valid() && (f.Share.Query.Version == "" || filepath.IsAbs(f.Share.Private) && filepath.Clean(f.Share.Private) == f.Share.Private)
	case f.Remote != nil:
		return f, len(f.Remote.Owner) == 64 && f.Remote.Query.Valid()
	case f.Transfer != nil:
		return f, len(f.Transfer.Owner) == 64 && f.Transfer.Change.Valid()
	case f.KeyChange != nil:
		return f, len(f.KeyChange.Owner) == 64 && f.KeyChange.Change.Valid(f.KeyChange.Passphrase)
	case f.PoolCreation != nil:
		return f, len(f.PoolCreation.Owner) == 64 && f.PoolCreation.Change.Valid()
	case f.Initialization != nil:
		return f, len(f.Initialization.Owner) == 64 && f.Initialization.Change.Valid()
	case f.Replacement != nil:
		return f, len(f.Replacement.Owner) == 64 && f.Replacement.Change.Valid()
	case f.Dataset != nil:
		return f, f.Dataset.Change.Valid() && len(f.Dataset.Owner) == 64
	case f.Volume != nil:
		return f, f.Volume.Query.Valid() && len(f.Volume.Owner) == 64
	case f.Restore != nil:
		return f, f.Restore.Valid()
	case f.Snapshot != nil:
		return f, f.Snapshot.Valid()
	case f.Delete != nil:
		return f, f.Delete.Valid()
	case f.Mount != nil:
		return f, f.Mount.Valid()
	case f.Request != nil && (f.Request.Smart != nil || f.Request.Action == "saveSmart" || f.Request.Action == "openSmart"):
		return f, f.Request.ValidSmart()
	case f.Request != nil && f.Request.IsCredential():
		return f, f.Request.ValidCredential()
	case f.Request != nil && f.Request.IsReplica():
		return f, f.Request.ValidReplica()
	default:
		return f, true
	}
}

var snapshotGrants zfs.SnapshotGrants
var deleteGrants zfs.DeleteGrants
var directoryManager = directories.Native()
var processManager = processes.Native()
var packageManager packages.Manager
var serviceManager = services.Native()
var powerManager = power.Native()
var identityManager = identities.Native()
var shareManager = func() *shares.Manager {
	m := shares.Native()
	m.ExportProof = directories.ExportProof
	m.IdentityProof = identities.ShareProof
	return m
}()
var remoteManager = remotes.Native()
var volumes zfs.VolumeManager

func (frame taskFrame) needsPoolApproval() bool {
	return frame.KeyChange != nil && frame.KeyChange.Change.Confirmed || frame.PoolCreation != nil && frame.PoolCreation.Change.Confirmed || frame.Transfer != nil && frame.Transfer.Change.Confirmed
}

func (e endpoint) serveEditor(c *net.UnixConn, body []byte, poolConfirm bool) {
	frame, ok := decodeEditor(body, time.Now())
	if e.owner != 0 || !ok || poolConfirm != frame.needsPoolApproval() {
		return
	}
	// 账户重建后旧进程仍可能持有原 UID，禁止继续使用启动时的授权。
	if !e.currentWeb() {
		return
	}
	// 接收队列中的等待也消耗操作期限，不能为积压请求重置计时。
	if !frame.validAt(time.Now()) {
		return
	}
	ctx, cancel := context.WithDeadline(context.Background(), frame.Deadline)
	defer cancel()
	c.SetDeadline(time.Now().Add(frame.timeout() + 15*time.Second))
	var result any
	if d := frame.Process; d != nil {
		result = processManager.Apply(ctx, *d)
	} else if d := frame.Package; d != nil {
		result = packageManager.Apply(ctx, *d)
	} else if d := frame.Service; d != nil {
		result = serviceManager.Apply(ctx, *d)
	} else if d := frame.Power; d != nil {
		result = powerManager.Apply(ctx, *d)
	} else if d := frame.Directory; d != nil {
		if d.Query.Action == "search" || d.Query.Transfer() {
			if searchDisconnected(c) {
				return
			}
			go watchSearch(ctx, c, cancel)
		}
		result = runDevice(ctx, diskSlot, func() directories.Result { return directoryManager.Apply(ctx, *d) }, directories.Result{Code: "unavailable"}, directories.Result{Code: "unknown"})
	} else if d := frame.Identity; d != nil {
		result = identityManager.Apply(ctx, *d)
	} else if d := frame.Share; d != nil {
		result = runDevice(ctx, diskSlot, func() shares.Result {
			q := d.Query
			if q.Version != "" {
				q.Private = d.Private
			}
			return shareManager.Apply(ctx, d.Owner, q)
		}, shares.Result{Code: "unavailable"}, shares.Result{Code: "unknown"})
	} else if d := frame.Remote; d != nil {
		result = remoteManager.Apply(ctx, d.Owner, d.Query)
	} else if d := frame.Transfer; d != nil {
		result = runDevice(ctx, diskSlot, func() zfs.TransferReport {
			return d.apply(ctx, func(ctx context.Context, q zfs.Transfer) zfs.TransferReport {
				return zfs.TransferPoolState(ctx, q, poolApproval(c))
			})
		}, zfs.TransferReport{Code: "unavailable"}, zfs.TransferReport{Code: "unknown"})
	} else if d := frame.KeyChange; d != nil {
		result = runDevice(ctx, diskSlot, func() zfs.KeyReport {
			return d.apply(ctx, func(ctx context.Context, q zfs.KeyChange) zfs.KeyReport {
				return zfs.ManageKeys(ctx, q, d.Passphrase, poolApproval(c))
			})
		}, zfs.KeyReport{Code: "unavailable"}, zfs.KeyReport{Code: "unknown"})
	} else if d := frame.PoolCreation; d != nil {
		result = runDevice(ctx, diskSlot, func() zfs.CreationReport {
			return d.apply(ctx, func(ctx context.Context, q zfs.PoolCreation) zfs.CreationReport {
				return zfs.CreatePool(ctx, q, poolApproval(c))
			})
		}, zfs.CreationReport{Code: "unavailable"}, zfs.CreationReport{Code: "unknown"})
	} else if d := frame.Initialization; d != nil {
		result = runDevice(ctx, diskSlot, func() disks.InitReport { return d.apply(ctx, zfs.Initialize) }, disks.InitReport{Code: "unavailable"}, disks.InitReport{Code: "unknown"})
	} else if d := frame.Replacement; d != nil {
		result = runDevice(ctx, diskSlot, func() zfs.ReplacementReport { return d.apply(ctx, zfs.Replace) }, zfs.ReplacementReport{Code: "unavailable"}, zfs.ReplacementReport{Code: "unknown"})
	} else if d := frame.Dataset; d != nil {
		result = runDevice(ctx, diskSlot, func() zfs.Report { return datasetTickets.apply(ctx, *d, zfs.Properties) }, zfs.Report{Code: "unavailable"}, zfs.Report{Code: "unknown"})
	} else if v := frame.Volume; v != nil {
		result = runDevice(ctx, diskSlot, func() zfs.VolumeResult { return volumes.Change(ctx, v.Owner, v.Query) }, zfs.VolumeResult{Code: "unavailable"}, zfs.VolumeResult{Code: "unknown"})
	} else if frame.Restore != nil {
		result = runDevice(ctx, diskSlot, func() zfs.RestoreResult { return snapshotGrants.Restore(ctx, *frame.Restore) }, zfs.RestoreResult{Code: "unavailable"}, zfs.RestoreResult{Code: "unknown"})
	} else if frame.Snapshot != nil {
		result = runDevice(ctx, diskSlot, func() zfs.SnapshotResult { return snapshotGrants.Run(ctx, *frame.Snapshot) }, zfs.SnapshotResult{Code: "unavailable"}, zfs.SnapshotResult{Code: "unknown"})
	} else if frame.Delete != nil {
		result = runDevice(ctx, diskSlot, func() zfs.DeleteResult { return deleteGrants.Run(ctx, *frame.Delete) }, zfs.DeleteResult{Code: "unavailable"}, zfs.DeleteResult{Code: "unknown"})
	} else if frame.Mount != nil {
		result = runMount(ctx, diskSlot, func() disks.MountResult { return disks.Mount(ctx, *frame.Mount, true) })
	} else if frame.Request.IsReplica() && frame.Request.Action != "listReplication" || frame.Request.IsSchedule() && frame.Request.Action != "openSchedule" {
		// 预览和保存读取数据集。同步持有设备槽直到任务发布或恢复结束。
		select {
		case diskSlot <- struct{}{}:
			defer func() { <-diskSlot }()
			result = tasks.Edit(ctx, *frame.Request)
		default:
			result = tasks.Result{Code: "unavailable"}
		}
	} else {
		r := tasks.Edit(ctx, *frame.Request)
		if r.DeletedCloud && !remoteManager.Forget(frame.Request.Draft.Name) {
			r.Code = "unknown"
		}
		result = r
	}
	reply, _ := json.Marshal(result)
	if len(reply) > frameLimit {
		return
	}
	c.Write(reply)
}

// 双方各发一帧后关闭写端，额外参数和第二帧一律拒绝。
func exact(r io.Reader, want string) bool {
	b, err := io.ReadAll(io.LimitReader(r, int64(len(want)+1)))
	return err == nil && string(b) == want
}

func peer(c *net.UnixConn, uid uint32) bool {
	raw, err := c.SyscallConn()
	if err != nil {
		return false
	}
	var ok bool
	err = raw.Control(func(fd uintptr) {
		cred, err := syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
		ok = err == nil && cred.Uid == uid
	})
	return err == nil && ok
}

func (f taskFrame) validAt(now time.Time) bool {
	remaining := f.Deadline.Sub(now)
	return remaining > 0 && remaining <= f.timeout()
}

// 诊断与执行证据沿用短帧，只有编辑对象允许携带脚本。
func readFrame(r io.Reader) (string, []byte, error) {
	reader := bufio.NewReader(r)
	first, err := reader.Peek(1)
	if err != nil {
		return "", nil, err
	}
	if first[0] == 'T' {
		return readTransfer(reader)
	}
	if first[0] == 'P' {
		return readPoolConfirmation(reader)
	}
	limit := 300
	if first[0] == 'j' {
		limit = 4096
	}
	if first[0] == 'd' {
		limit = 1024
	}
	if first[0] == '{' {
		limit = frameLimit
	}
	body, err := io.ReadAll(io.LimitReader(reader, int64(limit+1)))
	if err != nil {
		return "", nil, err
	}
	if len(body) > limit {
		return "", nil, errors.New("请求帧过长")
	}
	switch {
	case string(body) == historyFrame:
		return "smartHistory", body, nil
	case string(body) == listenersFrame:
		return "listeners", body, nil
	case string(body) == eventsFrame:
		return "poolEvents", body, nil
	case string(body) == request:
		return "diagnose", body, nil
	case bytes.HasPrefix(body, []byte("disk ")):
		return "disk", body[5:], nil
	case bytes.HasPrefix(body, []byte("journal ")):
		return "journal", body[8:], nil
	case bytes.HasPrefix(body, []byte("task ")):
		return "task", body, nil
	case body[0] == '{':
		return "editor", body, nil
	default:
		return "", nil, errors.New("未知请求帧")
	}
}

// 请求结束时客户端已半关闭写端。只有完全断开或套接字异常才停止搜索。
func searchDisconnected(c *net.UnixConn) bool {
	raw, err := c.SyscallConn()
	if err != nil {
		return true
	}
	closed := true
	err = raw.Control(func(fd uintptr) {
		p := []unix.PollFd{{Fd: int32(fd)}}
		n, e := unix.Poll(p, 0)
		closed = n != 0 || e != nil
	})
	return err != nil || closed
}

func watchSearch(ctx context.Context, c *net.UnixConn, cancel context.CancelFunc) {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if searchDisconnected(c) {
				cancel()
				return
			}
		}
	}
}

// 编辑帧包含多种特权请求，先做完整解码和互斥检查，再核对动作。
func observationFrame(kind string, body []byte) bool {
	switch kind {
	case "diagnose", "listeners", "poolEvents", "journal", "task":
		return true
	case "editor":
		f, ok := decodeEditor(body, time.Now())
		if !ok {
			return false
		}
		switch {
		case f.Process != nil:
			return f.Process.Query.Action == "summary" || f.Process.Query.Action == "list"
		case f.Service != nil:
			return f.Service.Query.Action == "list" || f.Service.Query.Action == "detail"
		case f.Identity != nil:
			return f.Identity.Query.Action == "list"
		case f.Share != nil:
			return f.Share.Query.Action == "list"
		}
	}
	return false
}
