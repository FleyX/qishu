package directories

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

const textLimit = 64 << 10
const bom = "\ufeff"

func (q Request) Editor() bool {
	switch q.Action {
	case "openText", "saveText", "saveTextAs", "overwriteText":
		return true
	}
	return false
}
func (q Request) validEditor(b Request) bool {
	if q.Relative == "" {
		return false
	}
	if q.Action == "openText" {
		return !q.Confirmed && b == q
	}
	if q.Draft == nil || len(q.Version) != 130 || !key.MatchString(q.Version[2:66]) || !key.MatchString(q.Version[66:]) {
		return false
	}
	b.Draft, b.Version = q.Draft, q.Version
	if q.Action == "overwriteText" {
		if !q.Confirmed {
			return false
		}
		b.Target = q.FullPath()
	}
	if q.Action == "saveTextAs" {
		b.Destination = q.Destination
		if strings.Contains(q.Destination, "/") || !dataPath(filepath.Dir(q.FullPath())+"/"+q.Destination) {
			return false
		}
		if q.Proof != "" {
			b.User, b.Group, b.Mode, b.DefaultIDs = q.User, q.Group, q.Mode, q.DefaultIDs
			if q.User == "" || q.Group == "" || q.DefaultIDs == "" || !mode.MatchString(q.Mode) || bits(q.Mode) > 0777 {
				return false
			}
		}
	}
	return q == b
}

// 只接受能经编辑器无损往返的文本。没有换行时新增行使用 LF。
func textFormat(raw string) string {
	if !utf8.ValidString(raw) {
		return ""
	}
	format := "0"
	if strings.HasPrefix(raw, bom) {
		format = "1"
		raw = strings.TrimPrefix(raw, bom)
	}
	if strings.Contains(raw, "\r") {
		raw = strings.ReplaceAll(raw, "\r\n", "")
		if strings.ContainsAny(raw, "\r\n") {
			return ""
		}
		format += "C"
	} else {
		format += "L"
	}
	for _, r := range raw {
		if r == '\ufeff' || unicode.IsControl(r) && r != '\n' && r != '\t' {
			return ""
		}
	}
	return format
}
func encodeDraft(draft, format string) (string, string) {
	if textFormat(draft) != "0L" {
		return "", "unsupportedText"
	}
	if format[0] == '1' {
		draft = bom + draft
	}
	if format[1] == 'C' {
		draft = strings.ReplaceAll(draft, "\n", "\r\n")
	}
	if len(draft) > textLimit {
		return "", "tooLarge"
	}
	return draft, "ok"
}

func (m *Manager) edit(ctx context.Context, f Frame, q Request, g grant) Result {
	stale := Result{Code: "stale"}
	p, n, c := m.walkWrite(ctx, q, parent(q.Relative), true)
	if c != "ok" {
		return Result{Code: c}
	}
	defer unix.Close(p)
	name := filepath.Base(q.Relative)
	fd, dir, s, c := child(p, name)
	if fd < 0 {
		return stale
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	if c == "acl" {
		return Result{Code: c}
	}
	attrs, e := unix.Flistxattr(fd, nil)
	if dir || c != "ok" || e != nil || attrs != 0 || s.Mount != n.Mount {
		return Result{Code: "unsafe"}
	}
	var st unix.Stat_t
	var birth unix.Statx_t
	if unix.Fstat(fd, &st) != nil || unix.Statx(fd, "", unix.AT_EMPTY_PATH, unix.STATX_BTIME, &birth) != nil || birth.Mask&unix.STATX_BTIME == 0 {
		return stale
	}
	id := childIdentity(q, q.Relative, st)
	// 签名约束原会话、对象与格式。仅同一对象的内容漂移可进入差异核对。
	sign := func(identity, version string) string {
		h := hmac.New(sha256.New, []byte(m.editorKey))
		fmt.Fprintf(h, "%s:%s:%q:%q:%s:%s:%d:%v:%s:%s", f.Owner, q.Proof, q.Path, q.Relative, q.Revision, s.Device, s.Inode, birth.Btime, identity, version)
		return version + fmt.Sprintf("%x", h.Sum(nil))
	}
	if q.Action == "openText" {
		if id != q.Identity {
			return stale
		}
	} else if !hmac.Equal([]byte(q.Version), []byte(sign(q.Identity, q.Version[:66]))) {
		return stale
	}
	if st.Size > textLimit {
		return Result{Code: "tooLarge"}
	}
	raw, e := io.ReadAll(io.LimitReader(file, textLimit+1))
	current := func() bool {
		return ctx.Err() == nil && m.currentDir(ctx, q, parent(q.Relative), p) && sameChild(p, name, s)
	}
	if e != nil || int64(len(raw)) != st.Size || !current() {
		return stale
	}
	text := string(raw)
	format := textFormat(text)
	if format == "" {
		return Result{Code: "unsupportedText"}
	}
	version := sign(id, format+fmt.Sprintf("%x", sha256.Sum256(raw)))
	result := Result{Code: "ok", Text: &text, Identity: id, Version: version}
	if q.Action == "openText" {
		return result
	}
	next, c := encodeDraft(*q.Draft, q.Version[:2])
	if c != "ok" {
		return Result{Code: c}
	}
	base := baseline{Frame: f, Node: n, Digest: sha256.Sum256([]byte(next))}
	base.Node.Evidence += "|" + version
	if q.Action == "saveTextAs" {
		uid, gid, ok := m.resolve(q.User, q.Group)
		if !ok || uid < 0 || gid < 0 || fmt.Sprintf("%d:%d", uid, gid) != q.DefaultIDs {
			return Result{Code: "identity"}
		}
		base.Next = Permissions{uid, gid, octal(bits(q.Mode))}
		var dst unix.Stat_t
		if unix.Fstatat(p, q.Destination, &dst, unix.AT_SYMLINK_NOFOLLOW) != unix.ENOENT {
			return Result{Code: "unsafe"}
		}
	} else if version != q.Version && (q.Action != "overwriteText" || base != g.base) {
		// 只有冲突响应发放强确认票据，绑定刚展示的版本和草稿摘要。
		base.Frame.Query.Action = "overwriteText"
		result = m.issue(f, base, result)
		if result.Code == "preview" {
			result.Code = "conflict"
		}
		return result
	}
	if !q.Confirmed {
		if q.Action == "saveTextAs" {
			return m.issue(f, base, Result{Next: &base.Next})
		}
		return m.issue(f, base, Result{})
	}
	if base != g.base || !time.Now().Before(g.expires) || !current() {
		return stale
	}
	if q.Action == "saveTextAs" {
		return publishText(p, q.Destination, next, base.Next, g.expires, func() bool {
			// 同步可能阻塞，发布前重新解析默认身份并核实授权目录和原件。
			uid, gid, ok := m.resolve(q.User, q.Group)
			return ok && uid == base.Next.UID && gid == base.Next.GID && current() && ctx.Err() == nil
		})
	}
	q.Identity = id
	// 共享映射写入可能不再推进 ctime，交换前还要按内容核对。
	verify := func() bool {
		latest, err := io.ReadAll(io.NewSectionReader(file, 0, textLimit+1))
		return err == nil && string(latest) == text && current() && time.Now().Before(g.expires)
	}
	return m.replace(ctx, q, strings.NewReader(next), int64(len(next)), verify)
}

// 匿名文件完成同步后才以新名称链接，不覆盖同名对象，也不留下半写的可见文件。
func publishText(p int, name, text string, perm Permissions, expires time.Time, current func() bool) Result {
	fd, e := unix.Openat(p, ".", unix.O_TMPFILE|unix.O_RDWR|unix.O_CLOEXEC, 0600)
	if e != nil {
		return stageFailure(e)
	}
	file := os.NewFile(uintptr(fd), name)
	defer file.Close()
	if _, e = file.WriteString(text); e != nil {
		return stageFailure(e)
	}
	attrs, e := unix.Flistxattr(fd, nil)
	if e != nil || attrs != 0 || file.Chown(perm.UID, perm.GID) != nil || unix.Fchmod(fd, bits(perm.Mode)) != nil {
		return Result{Code: "unsafe"}
	}
	if e = file.Sync(); e != nil {
		return stageFailure(e)
	}
	if !current() || !time.Now().Before(expires) {
		return Result{Code: "stale"}
	}
	if e = unix.Linkat(unix.AT_FDCWD, fmt.Sprintf("/proc/self/fd/%d", fd), p, name, unix.AT_SYMLINK_FOLLOW); e != nil {
		return stageFailure(e)
	}
	s, c := metadata(fd)
	if c != "ok" || s.Permissions != perm || unix.Fsync(p) != nil || !current() || !sameChild(p, name, s) {
		return Result{Code: "unknown"}
	}
	return Result{Code: "ok"}
}
