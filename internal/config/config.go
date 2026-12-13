package config

import (
	"encoding/json/v2"
	"errors"
	"io"
	"net/netip"
	"os"
	"syscall"
)

type Config struct {
	Listen  string `json:"listen"`
	Mode    string `json:"mode"`
	DataDir string `json:"-"`
}

func Load() (Config, error) {
	return load(os.Getuid(), os.Geteuid())
}

func load(uid, euid int) (Config, error) {
	if uid == 0 || uid != euid {
		return Config{}, errors.New("请用同一普通账户直接启动 Web，禁止 root 或切换有效身份")
	}

	c := Config{Listen: "127.0.0.1:7380", Mode: "mock"}
	mode, path := os.Getenv("QISHU_MODE"), os.Getenv("QISHU_CONFIG")
	if mode == "native" && path == "" {
		path = "/etc/qishu/config.json"
	}
	if path != "" {
		if err := readConfig(path, uid, &c); err != nil {
			return Config{}, err
		}
	}
	if mode != "" {
		c.Mode = mode
	}
	if listen := os.Getenv("QISHU_LISTEN"); listen != "" {
		c.Listen = listen
	}
	if err := c.validate(); err != nil {
		return Config{}, err
	}

	c.DataDir = os.Getenv("QISHU_DATA_DIR")
	if c.DataDir == "" && c.Mode == "native" {
		c.DataDir = "/var/lib/qishu"
	}
	if c.DataDir != "" {
		if err := checkDataDir(c.DataDir, uid); err != nil {
			return Config{}, err
		}
	}
	return c, nil
}

func (c Config) validate() error {
	if c.Mode != "mock" && c.Mode != "native" {
		return errors.New("请将 mode 或 QISHU_MODE 设为 mock 或 native")
	}
	// 认证和 TLS 落地前只开放回环地址。
	addr, err := netip.ParseAddrPort(c.Listen)
	if err != nil || !addr.Addr().IsLoopback() || addr.Addr().Zone() != "" || addr.Port() == 0 {
		return errors.New("请将 listen 或 QISHU_LISTEN 设为回环 IP 和非零端口，如 127.0.0.1:7380")
	}
	return nil
}

func readConfig(path string, uid int, c *Config) error {
	if err := checkParents(path, uid); err != nil {
		return err
	}
	unsafe := errors.New("请检查 QISHU_CONFIG 指向的普通文件须由 Web 账户持有且可读，权限为 0400 或 0600，禁止链接")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || (info.Mode() != 0400 && info.Mode() != 0600) {
		return unsafe
	}
	stat := info.Sys().(*syscall.Stat_t)
	if int(stat.Uid) != uid || stat.Nlink != 1 {
		return unsafe
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return unsafe
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return unsafe
	}

	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) > limit || json.Unmarshal(data, c, json.RejectUnknownMembers(true)) != nil {
		return errors.New("请检查 QISHU_CONFIG 为不超过 64 KiB 的 JSON 对象，仅允许 listen、mode 字符串且键不能重复")
	}
	return c.validate()
}
