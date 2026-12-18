package auth

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/mail"
	"net/netip"
	"net/smtp"
	"net/textproto"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

type ChannelConfig struct {
	Kind      string `json:"kind"`
	Endpoint  string `json:"endpoint"`
	Username  string `json:"username"`
	Secret    string `json:"secret"`
	Sender    string `json:"sender"`
	Recipient string `json:"recipient"`
}

func (s channelSender) valid(c ChannelConfig) bool {
	if len(c.Endpoint) > 2048 || len(c.Secret) > 1024 || strings.ContainsAny(c.Username+c.Secret+c.Sender+c.Recipient+c.Endpoint, "\x00\r\n") {
		return false
	}
	switch c.Kind {
	case "webhook", "wecom", "dingtalk", "feishu", "telegram", "bark":
		if c.Kind == "telegram" {
			if strings.TrimSpace(c.Recipient) == "" || len(c.Recipient) > 256 {
				return false
			}
		} else if c.Recipient != "" {
			return false
		}
		if c.Kind == "bark" {
			if strings.TrimSpace(c.Secret) == "" {
				return false
			}
		} else if c.Kind != "webhook" && c.Secret != "" {
			return false
		}
		u, err := url.Parse(c.Endpoint)
		return err == nil && u.Scheme == "https" && !strings.HasSuffix(u.Host, ":") && s.validTarget(u.Hostname(), u.Port(), 443) && u.User == nil && u.Fragment == "" && c.Username+c.Sender == ""
	case "smtp":
		for _, v := range []string{c.Sender, c.Recipient} {
			a, err := mail.ParseAddress(v)
			if err != nil || a.Address != v || len(v) > 254 {
				return false
			}
		}
		host, port := smtpTarget(c.Endpoint)
		return s.validTarget(host, port, 465) && (c.Username == "") == (c.Secret == "")
	}
	return false
}

func smtpTarget(endpoint string) (string, string) {
	// 保留原先未加方括号的纯 IPv6 主机写法。
	if host, port, err := net.SplitHostPort(endpoint); err == nil && port != "" {
		return host, port
	}
	return endpoint, ""
}

func (s channelSender) allowed(ip netip.Addr, port, standard uint16) bool {
	return ip.Zone() == "" && ((port == standard && publicIP(ip)) || slices.Contains(s.targets, netip.AddrPortFrom(ip.Unmap(), port)))
}

func (s channelSender) validTarget(host, raw string, standard uint16) bool {
	port := standard
	if raw != "" {
		n, err := strconv.ParseUint(raw, 10, 16)
		if err != nil || n == 0 || strconv.Itoa(int(n)) != raw {
			return false
		}
		port = uint16(n)
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return s.allowed(ip, port, standard)
	}
	// 创建时不解析域名，非默认端口至少需要一项部署授权。
	if port != standard && !slices.ContainsFunc(s.targets, func(t netip.AddrPort) bool { return t.Port() == port }) {
		return false
	}
	if len(host) > 253 || !strings.Contains(host, ".") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}

type channelSender struct {
	targets []netip.AddrPort
	lookup  func(context.Context, string, string) ([]netip.Addr, error)
	dial    func(context.Context, string, string) (net.Conn, error)
	roots   *x509.CertPool
	timeout time.Duration
}

func publicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return false
	}
	for _, block := range []string{"100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "2001::/23", "2001:db8::/32", "2002::/16"} {
		if netip.MustParsePrefix(block).Contains(ip) {
			return false
		}
	}
	return ip.Is4() || netip.MustParsePrefix("2000::/3").Contains(ip)
}

func (s channelSender) connect(ctx context.Context, network, address string, standard uint16) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, Invalid
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return nil, Invalid
	}
	if s.lookup == nil {
		s.lookup = net.DefaultResolver.LookupNetIP
	}
	if s.dial == nil {
		s.dial = (&net.Dialer{}).DialContext
	}
	ips, err := s.lookup(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	// 所有解析结果都须通过检查，直接拨号数字地址以避免二次解析。
	for _, ip := range ips {
		if !s.allowed(ip, uint16(n), standard) {
			return nil, Invalid
		}
	}
	err = Invalid
	for _, ip := range ips {
		var conn net.Conn
		conn, err = s.dial(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, err
}

func (s channelSender) send(ctx context.Context, c ChannelConfig, summary string) string {
	if s.timeout == 0 {
		s.timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	var err error
	if c.Kind != "smtp" {
		payload, _ := json.Marshal(c.message(summary))
		req, e := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint, bytes.NewReader(payload))
		if e != nil {
			return "unavailable"
		}
		req.Header.Set("Content-Type", "application/json")
		if c.Kind == "webhook" && c.Secret != "" {
			req.Header.Set("Authorization", "Bearer "+c.Secret)
		}
		tr := http.Transport{DialContext: func(_ context.Context, network, address string) (net.Conn, error) {
			return s.connect(ctx, network, address, 443)
		}, TLSClientConfig: &tls.Config{RootCAs: s.roots}, DisableKeepAlives: true, MaxResponseHeaderBytes: 16384}
		// 单次 RoundTrip 不跟随重定向，也不使用环境代理。
		res, e := tr.RoundTrip(req)
		if e == nil {
			defer res.Body.Close()
			if res.StatusCode/100 != 2 {
				return "rejected"
			}
			if c.Kind == "webhook" {
				return ""
			}
			return readReceipt(ctx, c.Kind, res.Body)
		}
		err = e
	} else {
		err = s.email(ctx, c, summary)
	}
	if err == nil {
		return ""
	}
	return deliveryFailure(ctx, err)
}

func readReceipt(ctx context.Context, kind string, reader io.Reader) string {
	const limit = 64 << 10
	body, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return deliveryFailure(ctx, err)
	}
	if len(body) > limit {
		return "unavailable"
	}
	// 到期关闭连接可能只读到 EOF，没有读取错误。明确的成功或拒绝回执仍然有效。
	result := receipt(kind, body)
	if result == "unavailable" && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "timeout"
	}
	return result
}

func deliveryFailure(ctx context.Context, err error) string {
	var n net.Error
	var p *textproto.Error
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.As(err, &n) && n.Timeout() {
		return "timeout"
	}
	if errors.As(err, &p) {
		return "rejected"
	}
	return "unavailable"
}

// 限制整个 SMTP 会话的入站字节，避免异常长的多行回复耗尽内存。
type boundedConn struct {
	net.Conn
	reader io.Reader
}

func (c boundedConn) Read(b []byte) (int, error) { return c.reader.Read(b) }

func (s channelSender) email(ctx context.Context, c ChannelConfig, summary string) error {
	host, port := smtpTarget(c.Endpoint)
	if port == "" {
		port = "465"
	}
	raw, err := s.connect(ctx, "tcp", net.JoinHostPort(host, port), 465)
	if err != nil {
		return err
	}
	defer raw.Close()
	stop := context.AfterFunc(ctx, func() { raw.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	if err = raw.SetDeadline(deadline); err != nil {
		return err
	}
	conn := tls.Client(boundedConn{raw, io.LimitReader(raw, 128<<10)}, &tls.Config{ServerName: host, RootCAs: s.roots})
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return err
	}
	defer client.Close()
	if c.Username != "" {
		if err = client.Auth(smtp.PlainAuth("", c.Username, c.Secret, host)); err != nil {
			return err
		}
	}
	if err = client.Mail(c.Sender); err != nil {
		return err
	}
	if err = client.Rcpt(c.Recipient); err != nil {
		return err
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err = fmt.Fprintf(w, "From: %s\r\nTo: %s\r\nSubject: Qishu\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n%s\r\n", c.Sender, c.Recipient, summary); err != nil {
		return err
	}
	return w.Close()
}
