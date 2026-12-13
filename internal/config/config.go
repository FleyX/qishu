package config

import (
	"fmt"
	"net/netip"
	"os"
)

type Config struct{ Listen, Mode string }

func Load() (Config, error) {
	c := Config{Listen: os.Getenv("QISHU_LISTEN"), Mode: os.Getenv("QISHU_MODE")}
	if c.Listen == "" {
		c.Listen = "127.0.0.1:7380"
	}
	if c.Mode == "" {
		c.Mode = "mock"
	}
	if c.Mode != "mock" && c.Mode != "native" {
		return c, fmt.Errorf("invalid QISHU_MODE %q", c.Mode)
	}
	// 认证和 TLS 落地前只开放回环地址。
	addr, err := netip.ParseAddrPort(c.Listen)
	if err != nil || !addr.Addr().IsLoopback() || addr.Port() == 0 {
		return c, fmt.Errorf("QISHU_LISTEN requires loopback IP and port")
	}
	return c, nil
}
