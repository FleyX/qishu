package directories

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"
)

// ReplaceWithHistory 供 Helper 内部编辑和上传提交复用。调用方持有设备槽并已核对会话、授权及写入确认。
// 输入只接受已核对的文件身份。先独立复制旧内容，再原子交换，避免旧打开句柄继续修改历史。
func (m *Manager) ReplaceWithHistory(ctx context.Context, q Request, src io.Reader) Result {
	expected := int64(-1)
	verify := func() bool { return true }
	if upload, ok := src.(*UploadStream); ok {
		if upload.Authorize == nil {
			return Result{Code: "invalid"}
		}
		expected = q.Size
		verify = upload.Authorize
	}
	return m.replace(ctx, q, src, expected, verify)
}
func (m *Manager) replace(ctx context.Context, q Request, src io.Reader, expected int64, verify func() bool) Result {
	q = Request{Action: "trash", Path: q.Path, Revision: q.Revision, Relative: q.Relative, Identity: q.Identity, Proof: q.Proof}
	failed, unknown, stale := Result{Code: "failed"}, Result{Code: "unknown"}, Result{Code: "stale"}
	if !q.Valid() || q.Proof == "" || ctx.Err() != nil {
		return stale
	}
	p, _, c := m.walkWrite(ctx, q, parent(q.Relative), true)
	if c != "ok" {
		return stale
	}
	defer unix.Close(p)
	name := filepath.Base(q.Relative)
	fd, dir, s, c := child(p, name)
	if fd < 0 {
		return stale
	}
	old := os.NewFile(uintptr(fd), name)
	defer old.Close()
	// 无法完整复制其他扩展属性时拒绝覆盖，防止隐式丢失安全标签。
	attributes, err := unix.Flistxattr(fd, nil)
	if dir || c != "ok" || err != nil || attributes != 0 || !matches(fd, q) {
		return stale
	}
	root, n, c := m.walkWrite(ctx, q, "", true)
	if c != "ok" {
		return stale
	}
	defer unix.Close(root)
	// 取消后仍需核对暂存归属，不能把已取消的上下文传给原生命令。
	v := vault{fd: -1, root: root, current: func() bool {
		check, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return m.currentDir(check, q, "", root) && m.currentDir(check, q, parent(q.Relative), p)
	}}
	defer v.close()
	if !v.load(ctx, root, n, q, true) || len(v.records) >= 10000 {
		return failed
	}
	created := v.timestamp()
	if created == 0 || !v.bound(-1, "") {
		return stale
	}
	id := rand.Text()
	d := privateDir(v.fd, id, true)
	if d < 0 {
		return failed
	}
	defer unix.Close(d)
	bound := func() bool { return v.bound(d, id) }
	info, err := old.Stat()
	if err != nil || !bound() {
		return unknown
	}
	saved, err := m.stage(ctx, d, "data", old, nil, info.Size(), bound)
	if err != nil {
		if !v.drop(d, id) {
			return unknown
		}
		return stageFailure(err)
	}
	if !bound() {
		return unknown
	}
	next, err := m.stage(ctx, d, "next", src, &s.Permissions, expected, bound)
	abort := func(result Result) Result {
		if !bound() || err == nil && !unlinkKnown(d, "next", next) || !unlinkKnown(d, "data", saved) || !v.drop(d, id) {
			return unknown
		}
		return result
	}
	if err != nil {
		return abort(stageFailure(err))
	}
	var t archiveTree
	if !bound() || !t.scan(ctx, d, "data", "", q.FullPath(), 0) || t.items[0].info != saved {
		return abort(failed)
	}
	record := Record{id, q.Relative, true, created, t.size, t.digest()}
	marked := func() bool {
		var current Record
		return bound() && readMark(d, &current) && current == record
	}
	if !writeMark(d, record, unix.XATTR_CREATE) || unix.Fsync(v.fd) != nil {
		return abort(failed)
	}
	again, _, c := m.walkWrite(ctx, q, parent(q.Relative), true)
	if c != "ok" {
		return abort(stale)
	}
	defer unix.Close(again)
	if !sameContent(ctx, d, saved, old, info.Size()) || !sameDirectory(p, again) || !marked() || !sameChild(d, "data", saved) || !sameChild(d, "next", next) || !sameChild(again, name, s) || ctx.Err() != nil {
		return abort(stale)
	}
	before, status := metadata(again)
	if status != "ok" || !trustedParent(before) || !verify() {
		return abort(stale)
	}
	after, status := metadata(again)
	exchanged := status == "ok" && before == after && ctx.Err() == nil && sameChild(d, "next", next) && sameChild(again, name, s) && m.renameVersion(d, "next", again, name, unix.RENAME_EXCHANGE) == nil
	// 交换尝试结束后立即释放授权锁，清理或复核历史均可能耗时。
	if upload, ok := src.(*UploadStream); ok && upload.Published != nil {
		upload.Published()
	}
	if !exchanged {
		return abort(failed)
	}
	// 交换后遇到意外对象不删除、不猜测回滚，保留两侧供本机核对。
	pin, _, displaced, code := child(d, "next")
	if pin >= 0 {
		defer unix.Close(pin)
	}
	s.Changed = displaced.Changed
	probe, _, published, status := child(again, name)
	if probe >= 0 {
		defer unix.Close(probe)
	}
	next.Changed = published.Changed
	if code != "ok" || status != "ok" || s != displaced || published != next || unix.Fsync(again) != nil || unix.Fsync(d) != nil {
		return unknown
	}
	if !marked() || !sameContent(ctx, d, saved, old, info.Size()) || !marked() || !sameChild(again, name, next) || !sameChild(d, "data", saved) {
		return unknown
	}
	if !unlinkKnown(d, "next", displaced) || unix.Fsync(d) != nil || !marked() {
		return unknown
	}
	return Result{Code: "ok"}
}

// 交换本身会改变 ctime，删除换出的原件前必须重新比对内容。
func sameContent(ctx context.Context, d int, saved stat, old *os.File, size int64) bool {
	fd, dir, s, c := child(d, "data")
	if fd < 0 {
		return false
	}
	file := os.NewFile(uintptr(fd), "data")
	defer file.Close()
	if dir || c != "ok" || s != saved {
		return false
	}
	a, b := sha256.New(), sha256.New()
	n, e := io.Copy(a, checkedReader{ctx, io.NewSectionReader(old, 0, 1<<63-1)})
	if e != nil || n != size {
		return false
	}
	n, e = io.Copy(b, checkedReader{ctx, file})
	return e == nil && n == size && bytes.Equal(a.Sum(nil), b.Sum(nil))
}
func unlinkKnown(d int, name string, s stat) bool {
	return sameChild(d, name, s) && unix.Unlinkat(d, name, 0) == nil
}

type checkedReader struct {
	ctx context.Context
	src io.Reader
}

func (r checkedReader) Read(b []byte) (int, error) {
	if e := r.ctx.Err(); e != nil {
		return 0, e
	}
	return r.src.Read(b)
}
func stageFailure(err error) Result {
	if errors.Is(err, unix.ENOSPC) || errors.Is(err, unix.EDQUOT) {
		return Result{Code: "space"}
	}
	return Result{Code: "failed"}
}
func (m *Manager) stage(ctx context.Context, d int, name string, src io.Reader, perm *Permissions, expected int64, bound func() bool) (stat, error) {
	fd, e := unix.Openat(d, name, unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_RDWR|unix.O_CLOEXEC, 0600)
	if e != nil {
		return stat{}, e
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	input, output := sha256.New(), sha256.New()
	n, e := m.copyVersion(file, io.TeeReader(checkedReader{ctx, src}, input))
	ok := e == nil && ctx.Err() == nil && (expected < 0 || n == expected)
	if ok {
		var count int64
		count, e = io.Copy(output, checkedReader{ctx, io.NewSectionReader(file, 0, 1<<63-1)})
		ok = e == nil && count == n && bytes.Equal(input.Sum(nil), output.Sum(nil))
	}
	if ok && !bound() {
		return stat{}, unix.ESTALE
	}
	if ok && perm != nil {
		ok = unix.Fchown(fd, perm.UID, perm.GID) == nil && unix.Fchmod(fd, bits(perm.Mode)) == nil
	}
	s, c := metadata(fd)
	if ok && c == "ok" && (perm == nil || *perm == s.Permissions) {
		if e = file.Sync(); e == nil {
			return s, nil
		}
	}
	if c == "ok" && bound() {
		unlinkKnown(d, name, s)
	}
	if e == nil {
		e = unix.EIO
	}
	return stat{}, e
}
