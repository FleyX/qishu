package shares

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"golang.org/x/sys/unix"
)

const (
	SMB     = "/etc/samba/smb.conf"
	smbFile = "/etc/samba/qishu/shares.conf"
	NFS     = "/etc/exports.d/qishu.exports"
	marker  = "# Qishu SHARE-001\n"
	include = "\n" + marker + "[global]\ninclude = " + smbFile + "\n"
	limit   = 1 << 20
)

type Status struct {
	State   string   `json:"state"`
	Service string   `json:"service"`
	Entries []string `json:"entries"`
	Missing []string `json:"missing"`
}
type References struct {
	Users    []string `json:"users"`
	Groups   []string `json:"groups"`
	UIDs     []uint32 `json:"uids"`
	GIDs     []uint32 `json:"gids"`
	Complete bool     `json:"complete"`
}
type View struct {
	Exports        []Export   `json:"exports"`
	ExportRevision string     `json:"exportRevision,omitempty"`
	Shares         []Share    `json:"shares"`
	ShareRevision  string     `json:"shareRevision,omitempty"`
	SMB            Status     `json:"smb"`
	NFS            Status     `json:"nfs"`
	Refs           References `json:"references"`
}
type snapshot struct {
	View
	main, managed, export     file
	others, external          string
	smbParent, nfsParent      string
	rules                     []string
	normalized, live, exports string
}
type file struct {
	Data string
	ID   string
	Gid  uint32
	Mode os.FileMode
}
type host struct {
	root string
	uid  uint32
	run  func(context.Context, string, ...string) (string, error)
}

func (h host) path(name string) string { return filepath.Join(h.root, name) }
func Native() *Manager {
	h := host{root: "/", run: command}
	return &Manager{host: h, shadowProbe: h.shadow}
}

type output struct{ data bytes.Buffer }

func (o *output) Write(p []byte) (int, error) {
	if len(p)+o.data.Len() > limit {
		return 0, io.ErrShortBuffer
	}
	return o.data.Write(p)
}
func command(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/"+name, args...)
	if name == "exportfs" || name == "zfs" || name == "smbd" {
		cmd.Path = "/usr/sbin/" + name
	}
	cmd.Env = []string{"LANG=C", "PATH=/usr/sbin:/usr/bin"}
	cmd.WaitDelay = time.Second
	var out, diag output
	cmd.Stdout = &out
	cmd.Stderr = &diag
	if err := cmd.Run(); err != nil {
		if name == "smbclient" && len(args) > 0 && strings.HasPrefix(args[0], "//127.0.0.1/") && ctx.Err() == nil {
			switch {
			case strings.Contains(out.data.String(), "tree connect failed: NT_STATUS_ACCESS_DENIED"):
				return "denied", nil
			case strings.Contains(out.data.String(), "tree connect failed: NT_STATUS_BAD_NETWORK_NAME"):
				return "absent", nil
			}
		}
		return "", err
	}
	// testparm 遇到未知选项仍会成功退出，不能据此认定配置有效。
	if name == "testparm" {
		for _, line := range strings.Split(diag.data.String(), "\n") {
			if line != "" && !strings.HasPrefix(line, "Load smb config files from ") && line != "Loaded services file OK." && !strings.HasPrefix(line, "Weak crypto is allowed ") && line != "Server role: ROLE_STANDALONE" {
				return "", errors.New("invalid configuration")
			}
		}
	}
	return out.data.String(), nil
}

var unsafeFile = errors.New("unsafe configuration")

func (h host) safe(path string, dir bool) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	st := info.Sys().(*syscall.Stat_t)
	if info.IsDir() != dir || st.Uid != h.uid || info.Mode().Perm()&0022 != 0 || !dir && (!info.Mode().IsRegular() || st.Nlink != 1 || info.Size() > limit || info.Mode()&^0777 != 0) {
		return nil, unsafeFile
	}
	for _, attr := range []string{"system.posix_acl_access", "system.posix_acl_default"} {
		if _, err := unix.Lgetxattr(path, attr, nil); err != unix.ENODATA && err != unix.ENOTSUP {
			return nil, unsafeFile
		}
	}
	return info, nil
}
func (h host) read(path string) (file, error) {
	info, err := h.safe(path, false)
	if err != nil {
		return file{}, err
	}
	f, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if err != nil {
		return file{}, err
	}
	defer f.Close()
	got, err := f.Stat()
	if err != nil || !os.SameFile(info, got) {
		return file{}, unsafeFile
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) != info.Size() || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return file{}, unsafeFile
	}
	st := info.Sys().(*syscall.Stat_t)
	return file{string(data), fmt.Sprintf("%d:%d:%d:%d:%d", st.Dev, st.Ino, st.Gid, info.Mode(), info.ModTime().UnixNano()), st.Gid, info.Mode()}, nil
}
func state(err error) string {
	switch {
	case errors.Is(err, os.ErrPermission):
		return "denied"
	case errors.Is(err, unsafeFile):
		return "conflict"
	case errors.Is(err, os.ErrNotExist):
		return "missing"
	default:
		return "unreadable"
	}
}
func (s *Status) service(err error) {
	switch {
	case err == nil:
		s.Service = "active"
	case errors.Is(err, os.ErrNotExist):
		s.Service = "missing"
	case errors.Is(err, os.ErrPermission):
		s.Service = "denied"
	default:
		s.Service = "unavailable"
	}
}
func (h host) dependencies(s *Status, names ...string) {
	for _, name := range names {
		if err := unix.Access(h.path(name), unix.X_OK); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				s.Missing = append(s.Missing, name)
				s.Service = "missing"
			} else {
				s.service(err)
			}
		}
	}
}

func (h host) observe(ctx context.Context) snapshot {
	v := snapshot{}
	v.Refs.Complete = true
	h.dependencies(&v.SMB, "/usr/bin/testparm", "/usr/bin/smbcontrol", "/usr/bin/smbclient", "/usr/sbin/smbd")
	h.dependencies(&v.NFS, "/usr/sbin/exportfs", "/usr/sbin/rpc.nfsd")
	if _, err := h.safe(h.path("/etc"), true); err != nil {
		v.SMB.State = state(err)
		v.NFS.State = state(err)
	} else {
		v.SMB.State = h.smb(ctx, &v)
		v.NFS.State = h.nfs(ctx, &v)
	}
	for _, s := range []*Status{&v.SMB, &v.NFS} {
		if s.Service == "" {
			s.Service = "unavailable"
		}
		if s.State != "ready" && s.State != "managed" || s.Service != "active" {
			v.Refs.Complete = false
		}
	}
	return v
}
func (m *Manager) References(ctx context.Context) References { return m.observe(ctx).Refs }

func (h host) listing(ctx context.Context) (string, error) {
	pong, err := h.run(ctx, "smbcontrol", "smbd", "ping")
	if err != nil {
		return "", err
	}
	if !strings.Contains(pong, "PONG from pid ") {
		return "", unsafeFile
	}
	list, err := h.run(ctx, "smbclient", "-g", "-L", "127.0.0.1", "-N", "-s", "/dev/null")
	if err != nil {
		return "", err
	}
	if !strings.Contains(list, "IPC|IPC$|") {
		return "", unsafeFile
	}
	return list, nil
}
func (h host) directory(dir string) (string, error) {
	info, err := h.safe(dir, true)
	if err != nil {
		return "", err
	}
	st := info.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%d:%d:%d:%d", st.Dev, st.Ino, st.Gid, info.Mode()), nil
}
func (h host) smb(ctx context.Context, v *snapshot) string {
	if _, err := h.safe(h.path("/etc/samba"), true); err != nil {
		return state(err)
	}
	var err error
	v.main, err = h.read(h.path(SMB))
	if err != nil {
		return state(err)
	}
	v.smbParent, err = h.directory(filepath.Dir(h.path(smbFile)))
	if err != nil && !os.IsNotExist(err) {
		return state(err)
	}
	v.managed, err = h.read(h.path(smbFile))
	if err != nil && !os.IsNotExist(err) {
		return state(err)
	}
	linked := strings.HasSuffix(v.main.Data, include)
	if linked != (v.managed.ID != "") {
		return "conflict"
	}
	if !linked {
		// 原子交换不能代替原文件保留额外属性，因此遇到扩展属性只读。
		if n, e := unix.Llistxattr(h.path(SMB), nil); n != 0 || e != nil && e != unix.ENOTSUP {
			return "conflict"
		}
		if _, e := os.Lstat(h.path(SMB + ".qishu-original")); !os.IsNotExist(e) || v.main.Gid != h.uid || v.main.Mode.Perm()&0400 == 0 {
			return "conflict"
		}
	}
	if !v.parseSMB(strings.TrimSuffix(v.main.Data, include)) {
		return "conflict"
	}
	if linked && !v.loadShares() {
		return "conflict"
	}
	if v.SMB.Service != "" {
		return "missing"
	}
	v.normalized, err = h.run(ctx, "testparm", "-s", h.path(SMB))
	if err != nil {
		return "invalid"
	}
	v.live, err = h.listing(ctx)
	v.SMB.service(err)
	if linked {
		return "managed"
	}
	return "ready"
}
func (h host) nfs(ctx context.Context, v *snapshot) string {
	f, err := h.read(h.path("/etc/exports"))
	if err != nil {
		return state(err)
	}
	digest := sha256.New()
	defer func() { v.others = fmt.Sprintf("%x", digest.Sum(nil)) }()
	fmt.Fprintf(digest, "%q%q", f.ID, f.Data)
	v.external += f.Data + "\n"
	if !v.parseNFS(f.Data) {
		return "conflict"
	}
	dir := h.path("/etc/exports.d")
	v.nfsParent, err = h.directory(dir)
	if err == nil {
		d, err := os.Open(dir)
		if err != nil {
			return state(err)
		}
		names, err := d.Readdirnames(257)
		d.Close()
		if err != nil && err != io.EOF {
			return state(err)
		}
		if len(names) > 256 {
			return "conflict"
		}
		slices.Sort(names)
		size := len(f.Data)
		for _, name := range names {
			if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".exports") {
				continue
			}
			f, err := h.read(filepath.Join(dir, name))
			if err != nil {
				return state(err)
			}
			if name == "qishu.exports" {
				if n, e := unix.Llistxattr(h.path(NFS), nil); n != 0 || e != nil && e != unix.ENOTSUP {
					return "conflict"
				}
				v.export = f
				var valid bool
				v.Exports, valid = parseManaged(f.Data)
				if !valid {
					return "conflict"
				}
				continue
			}
			size += len(f.Data)
			if size > limit {
				return "conflict"
			}
			fmt.Fprintf(digest, "%q%q%q", name, f.ID, f.Data)
			v.external += f.Data + "\n"
			if !v.parseNFS(f.Data) {
				return "conflict"
			}
		}
	} else if !os.IsNotExist(err) {
		return state(err)
	}

	entries := v.NFS.Entries
	if !v.parseNFS(v.export.Data) {
		return "conflict"
	}
	v.NFS.Entries = entries
	if v.NFS.Service != "" {
		return "missing"
	}
	v.exports, err = h.run(ctx, "exportfs", "-s")
	if err == nil {
		var threads []byte
		threads, err = os.ReadFile(h.path("/proc/fs/nfsd/threads"))
		if n, _ := strconv.Atoi(strings.TrimSpace(string(threads))); n <= 0 && !errors.Is(err, os.ErrPermission) {
			err = unsafeFile
		}
	}
	v.NFS.service(err)
	if v.NFS.Service == "active" {
		runtime := snapshot{}
		valid := runtime.parseNFS(v.exports)
		for _, id := range runtime.Refs.UIDs {
			if !slices.Contains(v.Refs.UIDs, id) {
				v.Refs.UIDs = append(v.Refs.UIDs, id)
			}
		}
		for _, id := range runtime.Refs.GIDs {
			if !slices.Contains(v.Refs.GIDs, id) {
				v.Refs.GIDs = append(v.Refs.GIDs, id)
			}
		}
		slices.Sort(runtime.rules)
		slices.Sort(v.rules)
		if !valid || !slices.Equal(runtime.rules, v.rules) {
			return "conflict"
		}
	}
	if v.export.ID != "" {
		if v.NFS.Service == "active" {
			if len(v.Exports) > 0 {
				configured, ok := effective(v.external+v.export.Data, false)
				live, valid := effective(v.exports, true)
				if !ok || !valid || !maps.Equal(configured, live) || !live.disjoint() {
					return "conflict"
				}
			}
			v.ExportRevision = fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%q%q%#v%q", digest.Sum(nil), v.nfsParent, v.export, v.exports))))
		}
		return "managed"
	}
	return "ready"
}

var localName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_.-]{0,62}\$?$`)

func (v *snapshot) parseSMB(raw string) bool {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasSuffix(line, "\\") {
			return false
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			name := strings.TrimSpace(line[1 : len(line)-1])
			if name == "" || len(name) > 128 || len(v.SMB.Entries) >= 256 {
				return false
			}
			if strings.EqualFold(name, "homes") || strings.Contains(name, "%") {
				v.Refs.Complete = false
			}
			if !strings.EqualFold(name, "global") {
				v.SMB.Entries = append(v.SMB.Entries, name)
			}
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			return false
		}
		key = strings.ToLower(strings.Join(strings.Fields(key), ""))
		if strings.Contains(val, "%") {
			v.Refs.Complete = false
		}
		switch key {
		case "include", "configfile", "configbackend", "registryshares", "copy", "usersharepath", "usersharemaxshares":
			return false
		case "validusers", "invalidusers", "writelist", "readonlylist", "readlist", "adminusers", "forceuser", "forcegroup", "guestaccount", "username", "user", "onlyuser", "users", "printeradmin":
			for _, id := range strings.Fields(strings.ReplaceAll(val, ",", " ")) {
				group := key == "forcegroup" || strings.HasPrefix(id, "@") || strings.HasPrefix(id, "+")
				if len(v.Refs.Users)+len(v.Refs.Groups) >= 512 {
					return false
				}
				if group {
					id = strings.TrimLeft(id, "@+")
				}
				if !localName.MatchString(id) {
					v.Refs.Complete = false
					continue
				}
				if group {
					if !slices.Contains(v.Refs.Groups, id) {
						v.Refs.Groups = append(v.Refs.Groups, id)
					}
				} else {
					if !slices.Contains(v.Refs.Users, id) {
						v.Refs.Users = append(v.Refs.Users, id)
					}
				}
			}
		case "path", "comment", "readonly", "writeable", "writable", "browseable", "browsable", "createmask", "directorymask", "inheritpermissions", "workgroup", "serverrole", "security", "guestok", "printable":
		default:
			v.Refs.Complete = false
		}
	}
	return true
}

// 仅比较能明确解释的地址规则和身份映射。无法解析时不能推断没有引用。
func (v *snapshot) parseNFS(data string) bool {
	for _, line := range strings.Split(data, "\n") {
		line, _, _ = strings.Cut(line, "#")
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		path := fields[0]
		if len(fields) < 2 || len(v.NFS.Entries) >= 256 || len(path) > 256 || !filepath.IsAbs(path) || filepath.Clean(path) != path || strings.ContainsAny(line, "\\\"") {
			return false
		}
		v.NFS.Entries = append(v.NFS.Entries, path)
		for _, client := range fields[1:] {
			address, options, ok := strings.Cut(client, "(")
			if !ok || !strings.HasSuffix(options, ")") || len(v.rules) >= 512 {
				return false
			}
			if _, err := netip.ParseAddr(address); err != nil {
				prefix, err := netip.ParsePrefix(address)
				if err != nil || prefix.Bits() == 0 {
					return false
				}
			}
			ids := map[string]string{}
			for _, option := range strings.Split(strings.TrimSuffix(options, ")"), ",") {
				switch option {
				case "ro", "rw", "sync", "async", "root_squash", "no_root_squash", "all_squash", "no_all_squash", "secure", "insecure", "wdelay", "no_wdelay", "hide", "nohide", "subtree_check", "no_subtree_check", "sec=sys", "no_auth_nlm", "auth_nlm", "secure_locks", "insecure_locks", "no_acl", "acl", "crossmnt", "no_pnfs", "pnfs", "no_security_label", "security_label":
					continue
				}
				key, value, ok := strings.Cut(option, "=")
				if !ok || key != "anonuid" && key != "anongid" || ids[key] != "" {
					return false
				}
				n, err := strconv.ParseUint(value, 10, 32)
				if err != nil {
					return false
				}
				ids[key] = value
				if key == "anonuid" {
					v.Refs.UIDs = append(v.Refs.UIDs, uint32(n))
				} else {
					v.Refs.GIDs = append(v.Refs.GIDs, uint32(n))
				}
			}
			rule := strings.Join([]string{path, address, ids["anonuid"], ids["anongid"]}, " ")
			if slices.Contains(v.rules, rule) {
				return false
			}
			v.rules = append(v.rules, rule)
		}
	}
	return true
}
