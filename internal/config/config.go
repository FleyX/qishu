package config

import (
	"encoding/json/v2"
	"errors"
	"io"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"syscall"
)

type Config struct {
	NotificationTargets []netip.AddrPort `json:"-"`
	NotificationDays    int              `json:"-"`
	TaskDays            int              `json:"-"`
	HistoryLimit        int              `json:"historyLimit"`
	IdleSeconds         int              `json:"idleSeconds"`
	LifetimeSeconds     int              `json:"lifetimeSeconds"`
	FailureLimit        int              `json:"failureLimit"`
	TrustedNetworks     []netip.Prefix   `json:"trustedNetworks"`
	TrustedProxies      []netip.Prefix   `json:"trustedProxies"`
	Listen              string           `json:"listen"`
	Mode                string           `json:"mode"`
	DataDir             string           `json:"-"`
}

func Load() (Config, error) {
	return load(os.Getuid(), os.Geteuid())
}

func load(uid, euid int) (Config, error) {
	return loadFrom(uid, euid, readPrivate)
}

func loadFrom(uid, euid int, read func(string, int) ([]byte, error)) (Config, error) {
	if uid == 0 || uid != euid {
		return Config{}, errors.New("请用同一普通账户直接启动 Web，禁止 root 或切换有效身份")
	}

	c := Config{Mode: "mock", IdleSeconds: 7200, LifetimeSeconds: 604800, FailureLimit: 5, HistoryLimit: 20}
	mode, path := os.Getenv("QISHU_MODE"), os.Getenv("QISHU_CONFIG")
	if mode == "native" {
		c.Mode = mode
	}
	if mode == "native" && path == "" {
		path = "/etc/qishu/config.json"
	}
	if path != "" {
		data, err := read(path, uid)
		if err != nil {
			return Config{}, err
		}
		if err := decode(data, &c); err != nil {
			return Config{}, err
		}
	}
	if mode != "" {
		c.Mode = mode
	}
	if listen := os.Getenv("QISHU_LISTEN"); listen != "" {
		c.Listen = listen
	}
	if c.Listen == "" {
		c.Listen = "127.0.0.1:7380"
		if c.Mode == "native" {
			c.Listen = "[::]:7380"
		}
	}
	if err := c.validate(); err != nil {
		return Config{}, err
	}

	if raw := os.Getenv("QISHU_NOTIFICATION_TARGETS"); raw != "" {
		for item := range strings.SplitSeq(raw, ",") {
			target, err := netip.ParseAddrPort(item)
			ip := target.Addr()
			if err != nil || !ip.IsPrivate() || ip.Is4In6() || ip.Zone() != "" || target.Port() == 0 {
				return Config{}, errors.New("QISHU_NOTIFICATION_TARGETS 须为逗号分隔的私网 IP 和非零端口组合")
			}
			c.NotificationTargets = append(c.NotificationTargets, target)
		}
	}
	if raw := os.Getenv("QISHU_NOTIFICATION_DAYS"); raw != "" {
		days, err := strconv.Atoi(raw)
		if err != nil || days < 1 || days > 3650 {
			return Config{}, errors.New("QISHU_NOTIFICATION_DAYS 须为 1 至 3650 的整数")
		}
		c.NotificationDays = days
	}
	if raw := os.Getenv("QISHU_TASK_DAYS"); raw != "" {
		days, err := strconv.Atoi(raw)
		if err != nil || days < 1 || days > 3650 {
			return Config{}, errors.New("QISHU_TASK_DAYS 须为 1 至 3650 的整数")
		}
		c.TaskDays = days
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
	if c.HistoryLimit < 1 || c.HistoryLimit > 100 {
		return errors.New("历史数量应在 1 到 100 之间")
	}
	if c.IdleSeconds < 1 || c.LifetimeSeconds < 1 || c.IdleSeconds > 31536000 || c.LifetimeSeconds > 31536000 || c.FailureLimit < 1 || c.FailureLimit > 100 {
		return errors.New("会话秒数应在 1 到 31536000 之间，失败阈值应在 1 到 100 之间")
	}
	if c.Mode != "mock" && c.Mode != "native" {
		return errors.New("请将 mode 或 QISHU_MODE 设为 mock 或 native")
	}
	for _, networks := range [][]netip.Prefix{c.TrustedNetworks, c.TrustedProxies} {
		if networks != nil && (len(networks) == 0 || c.Mode != "native") {
			return errors.New("可信网段和代理仅用于 native，请提供非空 CIDR 数组")
		}
		for _, p := range networks {
			if !p.IsValid() || p.Masked() != p || p.Addr().Is4In6() {
				return errors.New("请使用规范的 IPv4 或 IPv6 网络前缀")
			}
		}
	}
	if c.Listen == "" {
		return nil
	}
	addr, err := netip.ParseAddrPort(c.Listen)
	if err != nil || addr.Addr().IsMulticast() || (c.Mode == "mock" && !addr.Addr().IsLoopback()) || addr.Addr().Zone() != "" || addr.Port() == 0 {
		return errors.New("请将 listen 或 QISHU_LISTEN 设为 IP 和非零端口，mock 仅限回环，如 127.0.0.1:7380")
	}
	return nil
}

func readPrivate(path string, uid int) ([]byte, error) {
	if err := checkParents(path, uid); err != nil {
		return nil, err
	}
	unsafe := errors.New("请检查 QISHU_CONFIG 指向的普通文件须由 Web 账户持有且可读，权限为 0400 或 0600，禁止链接")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || (info.Mode() != 0400 && info.Mode() != 0600) {
		return nil, unsafe
	}
	stat := info.Sys().(*syscall.Stat_t)
	if int(stat.Uid) != uid || stat.Nlink != 1 {
		return nil, unsafe
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, unsafe
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, unsafe
	}

	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || len(data) > limit {
		return nil, unsafe
	}
	return data, nil
}

func decode(data []byte, c *Config) error {
	var fields map[string]any
	if json.Unmarshal(data, &fields) != nil || fields == nil || json.Unmarshal(data, c, json.RejectUnknownMembers(true)) != nil {
		return errors.New("请检查 QISHU_CONFIG 为不超过 64 KiB 的 JSON 对象，请核对字段、类型及重复键")
	}
	for key, value := range fields {
		if value == nil || (key == "listen" && c.Listen == "") {
			return errors.New("配置字段不得为 null，listen 不得为空")
		}
	}
	return c.validate()
}
