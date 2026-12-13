package app

import (
	"bufio"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qishu/internal/config"
	"qishu/internal/database"
	"qishu/internal/modules/auth"
	"qishu/internal/modules/monitor"
)

func TestAccessListener(t *testing.T) {
	testAccessListener(t, false)
}

func TestAccessTimeout(t *testing.T) {
	if os.Getenv("QISHU_TEST_ACCESS_TIMEOUT") != "1" {
		t.Skip("需等待真实 120 秒")
	}
	testAccessListener(t, true)
}

func testAccessListener(t *testing.T, timeout bool) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	must(os.Chmod(dir, 0700))
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	must(err)
	addr := l.Addr().String()
	path := filepath.Join(dir, "config.json")
	must(os.WriteFile(path, []byte(`{"listen":"`+addr+`"}`), 0600))
	t.Setenv("QISHU_CONFIG", path)
	t.Setenv("QISHU_MODE", "native")
	t.Setenv("QISHU_DATA_DIR", dir)
	t.Setenv("QISHU_LISTEN", "")
	c, err := config.Load()
	must(err)
	db, err := database.Open(ctx, dir)
	must(err)
	defer db.Close()
	s := auth.New(db, c)
	must(s.Admin(ctx, "admin", "synthetic", false))
	token, err := s.Login(ctx, "admin", "synthetic", "ip")
	must(err)
	v, err := s.Settings(ctx, token)
	must(err)
	cert, err := certificate(dir, net.IPv4(127, 0, 0, 1))
	must(err)
	roots := x509.NewCertPool()
	roots.AddCert(cert.Leaf)
	tc := &tls.Config{RootCAs: roots}
	done := make(chan error, 1)
	go func() { done <- serve(ctx, c, l, s, monitor.New("mock")) }()
	defer func() { cancel(); must(<-done) }()
	origin := "https://" + addr
	// 同一 HTTP/2 连接并发提交和订阅，验证取消旧订阅不打断提交。
	transport := &http.Transport{TLSClientConfig: tc.Clone(), ForceAttemptHTTP2: !timeout, ResponseHeaderTimeout: 4 * time.Second}
	defer transport.CloseIdleConnections()
	client := http.Client{Timeout: 4 * time.Second, Transport: transport}
	request := func(path, body string) *http.Request {
		r, err := http.NewRequest("POST", origin+"/api/settings"+path, strings.NewReader(body))
		must(err)
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", fmt.Sprintf("%x", sha256.Sum256([]byte("csrf:"+token))))
		r.AddCookie(&http.Cookie{Name: "__Host-qishu", Value: token})
		return r
	}
	subscribe := func() *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, "GET", origin+"/api/events?topic=operations", nil)
		must(err)
		req.AddCookie(&http.Cookie{Name: "__Host-qishu", Value: token})
		streamClient := http.Client{Transport: transport}
		res, err := streamClient.Do(req)
		must(err)
		if res.StatusCode != 200 || (!timeout && res.ProtoMajor != 2) {
			t.Fatal(res.Status, res.Proto)
		}
		frame := make([]byte, len("data: operations\n\n"))
		_, err = io.ReadFull(res.Body, frame)
		must(err)
		if string(frame) != "data: operations\n\n" {
			t.Fatal("missing initial snapshot")
		}
		return res
	}
	ended := func(stream *http.Response, limit time.Duration) {
		t.Helper()
		defer stream.Body.Close()
		done := make(chan error, 1)
		go func() { _, err := io.Copy(io.Discard, stream.Body); done <- err }()
		select {
		case err := <-done:
			must(err)
		case <-time.After(limit):
			t.Fatal("old subscription did not end")
		}
	}
	stream := subscribe()
	defer stream.Body.Close()
	// 在旧 TLS 连接上先送请求头，收到 100 Continue 后跨越切换才补齐确认正文。
	old, err := tls.Dial("tcp", addr, tc)
	must(err)
	defer old.Close()
	must(old.SetDeadline(time.Now().Add(5 * time.Second)))
	r := request("/confirm", "")
	r.Header.Set("Expect", "100-continue")
	r.Header.Set("Transfer-Encoding", "chunked")
	fmt.Fprintf(old, "POST /api/settings/confirm HTTP/1.1\r\nHost: %s\r\n", addr)
	must(r.Header.Write(old))
	fmt.Fprint(old, "\r\n")
	reader := bufio.NewReader(old)
	res, err := http.ReadResponse(reader, r)
	must(err)
	if res.StatusCode != 100 {
		t.Fatal(res.Status)
	}
	res.Body.Close()
	target := addr
	if timeout {
		spare, err := net.Listen("tcp4", "127.0.0.1:0")
		must(err)
		target = spare.Addr().String()
		must(spare.Close())
	}
	body := fmt.Sprintf(`{"revision":"%s","policy":{"idleSeconds":7200,"lifetimeSeconds":604800,"failureLimit":5,"historyLimit":20},"access":{"listen":"%s","trustedNetworks":["127.0.0.1/32"],"trustedProxies":[]},"confirmed":true,"confirmListen":"%s","password":"synthetic"}`, v.Revision, target, target)
	res, err = client.Do(request("", body))
	must(err)
	var result struct {
		Data struct{ Pending config.Pending }
	}
	must(json.NewDecoder(res.Body).Decode(&result))
	res.Body.Close()
	if result.Data.Pending.ID == "" {
		t.Fatal(res.Status)
	}
	ended(stream, time.Second)
	origin = "https://" + target
	stream = subscribe()
	defer stream.Body.Close()
	body = `{"id":"` + result.Data.Pending.ID + `"}`
	fmt.Fprintf(old, "%x\r\n%s\r\n0\r\n\r\n", len(body), body)
	res, err = http.ReadResponse(reader, r)
	must(err)
	res.Body.Close()
	if res.StatusCode != 409 {
		t.Fatal("stale connection", res.Status)
	}
	current, err := config.Load()
	must(err)
	if current.TrustedNetworks != nil {
		t.Fatal("premature commit")
	}
	if timeout {
		start := time.Now()
		ended(stream, 125*time.Second)
		if time.Since(start) < 118*time.Second {
			t.Fatal("early timeout")
		}
		for range 100 {
			v, err = s.Settings(ctx, token)
			must(err)
			if v.Pending == nil {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if v.Pending != nil || !v.Access.Equal(c.Access()) || !v.Writable {
			t.Fatal("rollback failed")
		}
		origin = "https://" + addr
		subscribe().Body.Close()
		return
	}
	res, err = client.Do(request("/confirm", body))
	must(err)
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatal(res.Status)
	}
	current, err = config.Load()
	must(err)
	if len(current.TrustedNetworks) != 1 {
		t.Fatal("not committed")
	}
}

func TestAccessRepair(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if os.Chmod(dir, 0700) != nil || os.WriteFile(path, []byte(`{"listen":"127.0.0.1:7380","trustedProxies":["127.0.0.1/32"]}`), 0600) != nil {
		t.Fatal("fixture")
	}
	t.Setenv("QISHU_CONFIG", path)
	t.Setenv("QISHU_MODE", "native")
	t.Setenv("QISHU_DATA_DIR", dir)
	t.Setenv("QISHU_LISTEN", "")
	c, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	db, err := database.Open(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_, port, _ := net.SplitHostPort(addr)
	l.Close()
	lock, err := lockWeb(dir)
	if err != nil {
		t.Fatal(err)
	}
	if RepairAccess(t.Context(), c, port) == nil {
		t.Fatal("live repair")
	}
	lock.Close()
	if err = RepairAccess(t.Context(), c, port); err != nil {
		t.Fatal(err)
	}
	actual, err := config.Load()
	if err != nil || actual.Listen != addr || actual.TrustedProxies != nil || len(actual.TrustedNetworks) != 1 || actual.TrustedNetworks[0].String() != "127.0.0.1/32" {
		t.Fatal("unsafe repair", err)
	}
}

func TestAccessRepairWithoutDataDir(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	t.Setenv("QISHU_LISTEN", "")
	if err := RepairAccess(t.Context(), config.Config{Mode: "mock"}, "7380"); err != config.InvalidPolicy {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("touched working directory", entries, err)
	}
}
