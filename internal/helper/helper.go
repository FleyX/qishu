package helper

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/user"
	"path/filepath"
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
	e := endpoint{socket, 0, uint32(os.Getegid()), uint32(uid)}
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
		e.handle(c)
		c.Close()
	}
}

func (e endpoint) handle(c *net.UnixConn) {
	if c.SetDeadline(time.Now().Add(timeout)) != nil || !peer(c, e.caller) {
		return
	}
	// 只检查自身受保护的端点，绝不把请求字段拼入路径。
	if e.safeDir() && e.matches(e.path, os.ModeSocket|0660) {
		b, err := io.ReadAll(io.LimitReader(c, 301))
		if err != nil || len(b) > 300 {
			return
		}
		if string(b) == request {
			io.WriteString(c, success)
		} else {
			serveEvidence(c, string(b))
		}
	}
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
