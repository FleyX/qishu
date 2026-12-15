package directories

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"golang.org/x/sys/unix"
)

func (q Request) Transfer() bool { return q.Action == "copy" || q.Action == "relocate" }

func plain(fd int) bool {
	n, e := unix.Flistxattr(fd, nil)
	return e == nil && n == 0
}

// 暂存目录只允许 Helper 访问。按后序的反向创建，再逐级同步目录项。
func (m *Manager) buildCopy(ctx context.Context, src int, name string, tmp int, t archiveTree, bound func() bool) (archiveTree, error) {
	dst := archiveTree{items: slices.Clone(t.items)}
	parents := map[string]stat{}
	first := len(t.items)
	partial := func(err error) (archiveTree, error) { return archiveTree{items: dst.items[first:]}, err }
	for i, v := range slices.Backward(t.items) {
		if !bound() {
			return partial(unix.ESTALE)
		}
		fd, dir, s, c := child(src, name+v.name)
		if fd < 0 {
			return partial(unix.ESTALE)
		}
		if c != "ok" || s != v.info || dir != v.dir || !plain(fd) {
			unix.Close(fd)
			return partial(unix.ESTALE)
		}
		path := "data" + v.name
		parentFD, e := unix.Openat2(tmp, filepath.Dir(path), &unix.OpenHow{Flags: flags, Resolve: confined})
		if e != nil {
			unix.Close(fd)
			return partial(e)
		}
		if !knownParent(parents, filepath.Dir(path), parentFD) || !bound() {
			unix.Close(fd)
			unix.Close(parentFD)
			return partial(unix.ESTALE)
		}
		leaf := filepath.Base(path)
		if dir {
			unix.Close(fd)
			d := privateDir(parentFD, leaf, true)
			unix.Close(parentFD)
			if d < 0 {
				return partial(unix.EIO)
			}
			ok := unix.Fchown(d, s.UID, s.GID) == nil && unix.Fchmod(d, bits(s.Mode)) == nil
			actual, code := metadata(d)
			unix.Close(d)
			if code == "ok" {
				dst.items[i].info = actual
				first = i
			}
			if !ok || code != "ok" || actual.Permissions != s.Permissions {
				return partial(unix.EIO)
			}
			parents[path] = actual
		} else {
			file := os.NewFile(uintptr(fd), name)
			st, e := file.Stat()
			if e == nil {
				dst.items[i].info, e = m.stage(ctx, parentFD, leaf, file, &s.Permissions, st.Size(), func() bool {
					return bound() && copyParent(tmp, filepath.Dir(path), parentFD)
				})
			}
			file.Close()
			unix.Close(parentFD)
			if e != nil {
				return partial(e)
			}
		}
		first = i
	}
	for i, v := range dst.items {
		if !v.dir {
			continue
		}
		if !bound() {
			return partial(unix.ESTALE)
		}
		fd, dir, s, c := child(tmp, "data"+v.name)
		if fd < 0 {
			return partial(unix.ESTALE)
		}
		v.info.Changed = s.Changed
		ok := dir && c == "ok" && s == v.info && unix.Fsync(fd) == nil
		unix.Close(fd)
		if !ok {
			return partial(unix.EIO)
		}
		dst.items[i].info = s
	}
	return dst, nil
}

func knownParent(parents map[string]stat, path string, fd int) bool {
	if path == "." {
		return true
	}
	s, c := metadata(fd)
	want, ok := parents[path]
	want.Changed = s.Changed
	return ok && c == "ok" && s == want
}

func copyParent(tmp int, path string, fd int) bool {
	fresh, err := unix.Openat2(tmp, path, &unix.OpenHow{Flags: flags, Resolve: confined})
	if err != nil {
		return false
	}
	defer unix.Close(fresh)
	return sameDirectory(fd, fresh)
}

// 先拒绝清单以外的内容，再按后序固定父目录，仅删除仍与本次创建记录匹配的单项。
func (t archiveTree) discardCopy(ctx context.Context, tmp int, full string, bound func() bool) bool {
	if !bound() {
		return false
	}
	list, ok := names(tmp)
	if !ok || len(t.items) == 0 {
		return ok && len(list) == 0
	}
	var actual archiveTree
	if !slices.Equal(list, []string{"data"}) || !actual.scan(ctx, tmp, "data", "", full, 0) || len(actual.items) != len(t.items) {
		return false
	}
	parents := map[string]stat{}
	for i, v := range t.items {
		if v.dir {
			// 创建和移除子项都会改变目录 ctime。
			v.info.Changed = actual.items[i].info.Changed
			parents["data"+v.name] = v.info
		}
		if v != actual.items[i] {
			return false
		}
	}
	for _, v := range t.items {
		path := "data" + v.name
		parent, leaf := filepath.Dir(path), filepath.Base(path)
		if !bound() {
			return false
		}
		p, err := unix.Openat2(tmp, parent, &unix.OpenHow{Flags: flags, Resolve: confined})
		if err != nil {
			return false
		}
		if !knownParent(parents, parent, p) {
			unix.Close(p)
			return false
		}
		fd, dir, s, c := child(p, leaf)
		flag := 0
		if v.dir {
			flag = unix.AT_REMOVEDIR
			v.info.Changed = s.Changed
		}
		removed := c == "ok" && dir == v.dir && s == v.info && bound() && copyParent(tmp, parent, p) && sameChild(p, leaf, s) && unix.Unlinkat(p, leaf, flag) == nil
		if fd >= 0 {
			unix.Close(fd)
		}
		unix.Close(p)
		if !removed {
			return false
		}
	}
	return true
}

func fingerprint(ctx context.Context, p int, path string, v member) ([32]byte, bool) {
	fd, dir, s, c := child(p, path)
	if fd < 0 {
		return [32]byte{}, false
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	if ctx.Err() != nil || c != "ok" || dir != v.dir || s != v.info || !plain(fd) {
		return [32]byte{}, false
	}
	var sum [32]byte
	if !dir {
		h := sha256.New()
		if _, e := io.Copy(h, checkedReader{ctx, f}); e != nil {
			return sum, false
		}
		h.Sum(sum[:0])
	}
	return sum, ctx.Err() == nil && sameChild(p, path, s)
}

func verifyPair(ctx context.Context, src, dst int, name, target string, a, b member) bool {
	x, ok := fingerprint(ctx, src, name+a.name, a)
	if !ok {
		return false
	}
	y, ok := fingerprint(ctx, dst, target+b.name, b)
	return ok && x == y && a.info.Permissions == b.info.Permissions
}

func (m *Manager) transfer(ctx context.Context, f Frame, q Request, g grant) Result {
	unsafe := Result{Code: "unsafe"}
	stale := Result{Code: "stale"}
	unknown := Result{Code: "unknown"}
	to := Request{Path: q.DestinationRoot, Revision: q.DestinationRevision, Proof: q.DestinationProof, Action: q.Action}
	src, a, c := m.walkWrite(ctx, q, parent(q.Relative), true)
	if c != "ok" {
		return unsafe
	}
	defer unix.Close(src)
	dst, b, c := m.walkWrite(ctx, to, parent(q.Destination), true)
	if c != "ok" {
		return unsafe
	}
	defer unix.Close(dst)
	name, target := filepath.Base(q.Relative), filepath.Base(q.Destination)
	full := to.Path + "/" + q.Destination
	var st unix.Stat_t
	if unix.Fstatat(dst, target, &st, unix.AT_SYMLINK_NOFOLLOW) != unix.ENOENT {
		return unsafe
	}
	pin, _, _, code := child(src, name)
	if pin < 0 {
		return stale
	}
	defer unix.Close(pin)
	if code != "ok" || !matches(pin, q) {
		return stale
	}
	var original archiveTree
	if !original.scan(ctx, src, name, "", q.FullPath(), 0) || len(original.items) > 10000 {
		return unsafe
	}
	for _, v := range original.items {
		if ctx.Err() != nil || !dataPath(full+v.name) || v.dir && v.info.Mount == b.Mount && v.info.Inode == b.Inode {
			return unsafe
		}
		fd, _, s, code := child(src, name+v.name)
		if fd < 0 {
			return stale
		}
		ok := code == "ok" && s == v.info && plain(fd) && (v.name != "" || matches(fd, q))
		unix.Close(fd)
		if !ok {
			return unsafe
		}
	}
	root := original.items[len(original.items)-1]
	base := baseline{Frame: f, Node: a, Next: root.info.Permissions, Digest: sha256.Sum256(fmt.Appendf(nil, "%#v:%s", b, original.digest()))}
	if !q.Confirmed {
		return m.issue(f, base, Result{Source: a.Source, Next: &base.Next})
	}
	if base != g.base || ctx.Err() != nil || !time.Now().Before(g.expires) {
		return stale
	}
	current := func() bool {
		return ctx.Err() == nil && m.currentDir(ctx, q, parent(q.Relative), src) && m.currentDir(ctx, to, parent(q.Destination), dst) && ctx.Err() == nil
	}
	if !current() {
		return stale
	}
	scratch := ".qishu-copy-" + rand.Text()
	tmp := privateDir(dst, scratch, true)
	if tmp < 0 {
		return unknown
	}
	defer unix.Close(tmp)
	bound := func() bool { return current() && privateBinding(dst, scratch, tmp) }
	staged, e := m.buildCopy(ctx, src, name, tmp, original, bound)
	abort := func(result Result) Result {
		if !staged.discardCopy(ctx, tmp, full, bound) || !bound() || unix.Unlinkat(dst, scratch, unix.AT_REMOVEDIR) != nil {
			return unknown
		}
		return result
	}
	if e != nil {
		return abort(stageFailure(e))
	}
	verify := func(p int, path string, published bool) bool {
		var left, right archiveTree
		if !current() || !left.scan(ctx, src, name, "", q.FullPath(), 0) || !slices.Equal(left.items, original.items) || !right.scan(ctx, p, path, "", full, 0) || len(right.items) != len(staged.items) {
			return false
		}
		// 发布只会改变最外层对象的 ctime，仍须核对 inode、权限和全部内容。
		if published {
			staged.items[len(staged.items)-1].info.Changed = right.items[len(right.items)-1].info.Changed
		}
		if !slices.Equal(right.items, staged.items) {
			return false
		}
		for i, v := range original.items {
			if !current() || !verifyPair(ctx, src, p, name, path, v, staged.items[i]) {
				return false
			}
		}
		var finalSource, finalTarget archiveTree
		return current() && finalSource.scan(ctx, src, name, "", q.FullPath(), 0) && slices.Equal(finalSource.items, original.items) &&
			finalTarget.scan(ctx, p, path, "", full, 0) && slices.Equal(finalTarget.items, staged.items) && current()
	}
	if !verify(tmp, "data", false) || !bound() {
		return abort(stale)
	}
	if m.renameVersion(tmp, "data", dst, target, unix.RENAME_NOREPLACE) != nil {
		return abort(Result{Code: "failed"})
	}
	if !bound() || unix.Unlinkat(dst, scratch, unix.AT_REMOVEDIR) != nil || unix.Fsync(dst) != nil || !verify(dst, target, true) {
		return unknown
	}
	if q.Action == "copy" {
		return Result{Code: "ok"}
	}
	targetIntact := func() bool {
		var tree archiveTree
		return current() && tree.scan(ctx, dst, target, "", full, 0) && slices.Equal(tree.items, staged.items) && current()
	}
	// 按后序删除。子项删除改变源目录 ctime，目录只能用 rmdir，绝不接管新项。
	for i, v := range original.items {
		if !current() {
			return unknown
		}
		flag := 0
		if v.dir {
			flag = unix.AT_REMOVEDIR
			fd, _, s, code := child(src, name+v.name)
			if fd >= 0 {
				unix.Close(fd)
			}
			if code != "ok" {
				return unknown
			}
			v.info.Changed = s.Changed
		}
		w := staged.items[i]
		if !verifyPair(ctx, src, dst, name, target, v, w) || !current() || !sameChild(dst, target+w.name, w.info) || !sameChild(src, name+v.name, v.info) || ctx.Err() != nil {
			return unknown
		}
		// 只向 unlinkat 传单个名称，防止中间目录在核对后被替换为链接。
		path := q.Relative + v.name
		leaf := filepath.Base(path)
		p, _, status := m.walkWrite(ctx, q, parent(path), true)
		if status != "ok" {
			return unknown
		}
		d, _, status := m.walkWrite(ctx, to, parent(q.Destination+w.name), true)
		if status != "ok" {
			unix.Close(p)
			return unknown
		}
		valid := sameChild(p, leaf, v.info) && sameChild(d, filepath.Base(q.Destination+w.name), w.info) && sameChild(dst, target, staged.items[len(staged.items)-1].info)
		unix.Close(d)
		if !valid || ctx.Err() != nil {
			unix.Close(p)
			return unknown
		}
		err := m.unlinkSource(p, leaf, flag)
		unix.Close(p)
		if err != nil {
			if targetIntact() && sameChild(src, name+v.name, v.info) {
				return Result{Code: "sourceRemaining"}
			}
			return unknown
		}
	}
	if unix.Fsync(src) != nil || !current() || unix.Fstatat(src, name, &st, unix.AT_SYMLINK_NOFOLLOW) != unix.ENOENT || !targetIntact() {
		return unknown
	}
	return Result{Code: "ok"}
}
