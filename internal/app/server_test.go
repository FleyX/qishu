package app

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"qishu/internal/config"
	"qishu/internal/database"
	"qishu/internal/modules/auth"
	"qishu/internal/modules/monitor"
	"syscall"
	"testing"
	"time"
)

func TestHTTPS(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cert, err := certificate(dir, net.IPv4(127, 0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(cert.Leaf)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- serve(ctx, config.Config{Mode: "native", DataDir: dir}, l, nil, monitor.New("mock")) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	client := http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}}
	for _, scheme := range []string{"https", "http"} {
		resp, err := client.Get(scheme + "://" + l.Addr().String() + "/api/health")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if (resp.StatusCode == 200) != (scheme == "https") {
			t.Fatal(resp.Status)
		}
	}
}

func TestDeploymentCertificate(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("QISHU_TLS_DNS_NAME", "*.example")
	if _, err := certificate(dir, net.IPv4(127, 0, 0, 1)); err == nil {
		t.Fatal("接受了通配域名")
	}
	t.Setenv("QISHU_TLS_DNS_NAME", "nas.example")
	cert, err := certificate(dir, net.IPv4(127, 0, 0, 1))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"nas.example", "localhost", "127.0.0.1"} {
		if err := cert.Leaf.VerifyHostname(name); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("QISHU_TLS_DNS_NAME", "other.example")
	again, err := certificate(dir, nil)
	if err != nil || !bytes.Equal(again.Certificate[0], cert.Certificate[0]) {
		t.Fatal("已有证书未保留", err)
	}
}

func TestUnsafeCertificate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "https.pem")
	ip := net.IPv4(127, 0, 0, 1)
	if _, err := certificate(dir, ip); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		before, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := certificate(dir, ip); err == nil {
			t.Fatal("accepted unsafe file")
		}
		after, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatal("changed file")
		}
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	check()
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(path, path+".link"); err != nil {
		t.Fatal(err)
	}
	check()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".link", path); err != nil {
		t.Fatal(err)
	}
	check()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestListen(t *testing.T) {
	for _, tc := range []struct {
		fail             error
		recoverAt, calls int
		want             error
	}{
		{syscall.EADDRNOTAVAIL, 3, 3, nil}, {syscall.EADDRNOTAVAIL, 0, 6, syscall.EADDRNOTAVAIL}, {syscall.EADDRINUSE, 0, 1, syscall.EADDRINUSE}, {syscall.EADDRNOTAVAIL, 0, 1, context.Canceled},
	} {
		ctx, cancel := context.WithCancel(t.Context())
		calls := 0
		bind := func(ctx context.Context, network, address string) (net.Listener, error) {
			calls++
			if calls == tc.recoverAt {
				return net.Listen(network, address)
			}
			if tc.want == context.Canceled {
				cancel()
			}
			return nil, &net.OpError{Op: "listen", Err: tc.fail}
		}
		l, err := listen(ctx, "127.0.0.1:0", bind, time.Millisecond)
		cancel()
		if l != nil {
			l.Close()
		}
		if calls != tc.calls || !errors.Is(err, tc.want) {
			t.Fatalf("calls=%d err=%v", calls, err)
		}
	}
}

func TestPendingSettingsBlockServeBeforeDatabase(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "config.json")
	for name, body := range map[string]string{path: `{"idleSeconds":1}`, filepath.Join(dir, "settings.pending"): `{}`} {
		if err := os.WriteFile(name, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("QISHU_MODE", "mock")
	t.Setenv("QISHU_DATA_DIR", dir)
	t.Setenv("QISHU_CONFIG", path)
	t.Setenv("QISHU_LISTEN", "")
	c, err := config.Load()
	if err != nil || c.IdleSeconds != 1 {
		t.Fatal("CLI load", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err = Serve(ctx, c); err != config.Recovery {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(dir, "qishu.db")); !os.IsNotExist(err) {
		t.Fatal("database touched")
	}
}

func TestServeOnlineReset(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err = os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("QISHU_DATA_DIR", dir)
	t.Setenv("QISHU_CONFIG", "")
	t.Setenv("QISHU_MODE", "mock")
	t.Setenv("QISHU_LISTEN", l.Addr().String())
	c, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(ctx, c.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := auth.New(db, c)
	if err = s.Admin(ctx, "owner", "synthetic", false); err != nil {
		t.Fatal(err)
	}
	token, err := s.Login(ctx, "owner", "synthetic", "loopback")
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	l.Close()
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, c) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	client := http.Client{Timeout: 8 * time.Second}
	url := "http://" + c.Listen + "/api/events?topic=operations"
	open := func() (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(&http.Cookie{Name: "qishu", Value: token})
		return client.Do(req)
	}
	res, err := open()
	for i := 0; err != nil && i < 200; i++ {
		time.Sleep(10 * time.Millisecond)
		res, err = open()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatal(res.Status)
	}
	other := c
	other.Listen = "127.0.0.1:0"
	bounded, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	if err = Serve(bounded, other); err != errWebLock {
		t.Fatalf("second Serve: %v", err)
	}
	// 与 admin-reset 一样，独立检查并打开库，不能复用 Web 的连接。
	if _, err = database.Check(ctx, c.DataDir); err != nil {
		t.Fatal(err)
	}
	cli, err := database.Open(ctx, c.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer cli.Close()
	if err = auth.New(cli, c).Admin(ctx, "owner", "replacement", true); err != nil {
		t.Fatal(err)
	}
	if data, err := io.ReadAll(res.Body); err != nil || string(data) != "data: operations\n\n" {
		t.Fatal(string(data), err)
	}
	denied, err := open()
	if err != nil {
		t.Fatal(err)
	}
	defer denied.Body.Close()
	if denied.StatusCode != 401 {
		t.Fatal(denied.Status)
	}
}

func TestWebLockRejectsLinks(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "web.lock")
	target := filepath.Join(dir, "other")
	if err := os.WriteFile(target, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, link := range []func(string, string) error{os.Symlink, os.Link} {
		if err := link(target, path); err != nil {
			t.Fatal(err)
		}
		if f, err := lockWeb(dir); err == nil {
			f.Close()
			t.Fatal("accepted link")
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}
