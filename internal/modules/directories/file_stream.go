package directories

import (
	"context"
	"crypto/rand"
	"fmt"
	"golang.org/x/sys/unix"
	"io"
	"os"
	"path/filepath"
	"time"
)

func (m *Manager) Transfer(ctx context.Context, f Frame, src *UploadStream, dst io.Writer) Result {
	q := f.Query
	if !f.Valid() || ctx.Err() != nil {
		return Result{Code: "invalid"}
	}
	if q.Action == "download" && dst != nil {
		stale := Result{Code: "stale"}
		fd, _, c := m.walkWrite(ctx, q, q.Relative, false)
		if fd < 0 {
			return stale
		}
		file := os.NewFile(uintptr(fd), "download")
		defer file.Close()
		info, e := file.Stat()
		if c != "ok" || e != nil || !info.Mode().IsRegular() || info.Size() != q.Size || !matches(fd, q) {
			return stale
		}
		if _, e = io.CopyN(dst, checkedReader{ctx, &downloadReader{file: file, query: q, manager: m, ctx: ctx, last: time.Now()}}, q.Size); e != nil {
			return Result{Code: "failed"}
		}
		again, _, c := m.walkWrite(ctx, q, q.Relative, false)
		if again < 0 {
			return stale
		}
		defer unix.Close(again)
		if c != "ok" || !matches(again, q) || !matches(fd, q) || ctx.Err() != nil {
			return stale
		}
		return Result{Code: "ok"}
	}
	if q.Action != "upload" || !q.Confirmed || src == nil || src.Reader == nil || src.Authorize == nil {
		return Result{Code: "invalid"}
	}
	g := m.grants[q.Ticket]
	delete(m.grants, q.Ticket)
	f.Query.Ticket = ""
	f.Query.Confirmed = false
	if g.base.Frame != f || !time.Now().Before(g.expires) {
		return Result{Code: "stale"}
	}
	bounded := *src
	bounded.Reader = &exactInput{src.Reader, q.Size}
	return m.upload(ctx, f, &bounded, g)
}

// 只发送读取后仍与原身份匹配的内容，避免把并发改写的字节继续交给 Web。
type downloadReader struct {
	file    *os.File
	query   Request
	manager *Manager
	ctx     context.Context
	last    time.Time
	sent    int
}

func (r *downloadReader) Read(p []byte) (int, error) {
	n, err := r.file.Read(p)
	// 按字节和时间双限复走授权路径，避免每个小块都查询 ZFS。
	r.sent += n
	if r.sent >= 8<<20 || time.Since(r.last) >= time.Second {
		fd, _, code := r.manager.walkWrite(r.ctx, r.query, r.query.Relative, false)
		if fd < 0 {
			return 0, unix.ESTALE
		}
		defer unix.Close(fd)
		if code != "ok" || !matches(fd, r.query) {
			return 0, unix.ESTALE
		}
		r.last = time.Now()
		r.sent = 0
	}
	if !matches(int(r.file.Fd()), r.query) || r.ctx.Err() != nil {
		return 0, unix.ESTALE
	}
	return n, err
}

// BeginPublish 返回结束发布的解锁函数，返回 nil 时禁止发布。
type BeginPublish func() func()

// 上传的网络输入在暂存和内容核验后，发布前再向 Web 核对授权。
type UploadStream struct {
	io.Reader
	Authorize func() bool
	Published func()
}

// 半关闭前必须恰好收到声明的字节数，短流不能成为历史交换的有效输入。
type exactInput struct {
	r    io.Reader
	left int64
}

func (x *exactInput) Read(p []byte) (int, error) {
	if int64(len(p)) > x.left+1 {
		p = p[:x.left+1]
	}
	n, e := x.r.Read(p)
	x.left -= int64(n)
	if x.left < 0 || e == io.EOF && x.left != 0 {
		return 0, io.ErrUnexpectedEOF
	}
	return n, e
}
func (m *Manager) upload(ctx context.Context, f Frame, src *UploadStream, g grant) Result {
	q := f.Query
	stale, unsafe := Result{Code: "stale"}, Result{Code: "unsafe"}
	p, n, c := m.walkWrite(ctx, q, q.Relative, true)
	if p < 0 {
		return unsafe
	}
	defer unix.Close(p)
	if c != "ok" || !matches(p, q) {
		return stale
	}
	name := q.Destination
	var st unix.Stat_t
	for i := 1; ; i++ {
		err := unix.Fstatat(p, name, &st, unix.AT_SYMLINK_NOFOLLOW)
		if err == unix.ENOENT {
			break
		}
		if err != nil || i > 10000 || ctx.Err() != nil {
			return unsafe
		}
		if q.Conflict == "skip" {
			return Result{Code: "skipped"}
		}
		if q.Conflict == "overwrite" {
			break
		}
		ext := filepath.Ext(q.Destination)
		name = fmt.Sprintf("%s (%d)%s", q.Destination[:len(q.Destination)-len(ext)], i, ext)
		if !dataPath(q.FullPath() + "/" + name) {
			return unsafe
		}
	}
	r := Result{Destination: name, Source: n.Source}
	base := baseline{Frame: f, Node: n}
	target := q
	target.Relative = filepath.Join(q.Relative, name)
	if err := unix.Fstatat(p, name, &st, unix.AT_SYMLINK_NOFOLLOW); err != nil && err != unix.ENOENT {
		return unsafe
	} else if err == nil {
		if q.Conflict != "overwrite" {
			return stale
		}
		fd, dir, s, code := child(p, name)
		if fd < 0 {
			return unsafe
		}
		defer unix.Close(fd)
		target.Identity = childIdentity(target, target.Relative, st)
		if dir || code != "ok" || !matches(fd, target) {
			return unsafe
		}
		base.Node.Evidence += target.Identity
		r.Current = &s.Permissions
		base.Next = s.Permissions
	} else {
		u, v, ok := m.resolve(q.User, q.Group)
		if !ok || u < 0 || v < 0 || fmt.Sprintf("%d:%d", u, v) != q.DefaultIDs {
			return Result{Code: "identity"}
		}
		base.Next = Permissions{u, v, octal(bits(q.Mode))}
	}
	r.Next = &base.Next
	base.Node.Evidence += "|" + name
	if src == nil {
		return m.issue(f, base, r)
	}
	if base != g.base || ctx.Err() != nil {
		return stale
	}
	if r.Current != nil {
		return m.ReplaceWithHistory(ctx, target, src)
	}
	// 同盘私有目录隔离暂存内容，授权属主也不能在发布前打开。
	tmp := ".qishu-upload-" + rand.Text()
	root, _, code := m.walkWrite(ctx, q, "", true)
	if root < 0 || code != "ok" {
		return stale
	}
	defer unix.Close(root)
	d := privateDir(root, tmp, true)
	if d < 0 {
		return Result{Code: "failed"}
	}
	defer unix.Close(d)
	bound := func() bool {
		check, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return m.currentDir(check, q, q.Relative, p) && privateBinding(root, tmp, d)
	}
	defer func() {
		if bound() {
			unix.Unlinkat(root, tmp, unix.AT_REMOVEDIR)
		}
	}()
	s, err := m.stage(ctx, d, "data", src, &base.Next, q.Size, bound)
	if err != nil {
		return stageFailure(err)
	}
	u, v, ok := m.resolve(q.User, q.Group)
	// 授权往返期间父目录改名、换权或暂存被替换时拒绝发布。
	before, status := metadata(p)
	published := false
	if status == "ok" && trustedParent(before) && ok && u == base.Next.UID && v == base.Next.GID && bound() && sameChild(d, "data", s) && ctx.Err() == nil && src.Authorize() {
		after, status := metadata(p)
		published = status == "ok" && before == after && privateBinding(root, tmp, d) && ctx.Err() == nil && sameChild(d, "data", s) && unix.Renameat2(d, "data", p, name, unix.RENAME_NOREPLACE) == nil
		if src.Published != nil {
			src.Published()
		}
	}
	if !published {
		if bound() {
			unlinkKnown(d, "data", s)
		}
		return stale
	}
	fd, _, actual, code := child(p, name)
	if fd >= 0 {
		defer unix.Close(fd)
	}
	s.Changed = actual.Changed
	if code != "ok" || s != actual || !bound() || unix.Fsync(p) != nil {
		return Result{Code: "unknown"}
	}
	return Result{Code: "ok", Destination: name}
}
