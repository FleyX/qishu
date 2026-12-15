package auth

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/textproto"
	"strings"
	"testing"
	"time"
)

func TestChannelDelivery(t *testing.T) {
	t.Run("public", func(t *testing.T) { testDelivery(t, false) })
	t.Run("private", func(t *testing.T) { testDelivery(t, true) })
}

func testDelivery(t *testing.T, private bool) {
	ctx := t.Context()
	svc, _ := fixture(t)
	svc.policy.Mode = "native"
	token := signedIn(t, svc, "test")
	received := make(chan string, 16)
	web := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer private-token" || r.Method != "POST" {
			t.Error("missing bearer")
		}
		switch r.URL.Path {
		case "/reject":
			http.Redirect(w, r, "/private", 302)
		case "/timeout":
			io.Copy(io.Discard, r.Body)
			<-r.Context().Done()
		default:
			b, _ := io.ReadAll(r.Body)
			received <- string(b)
		}
	}))
	defer web.Close()
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: web.TLS.Certificates})
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go receiveSMTP(conn, received)
		}
	}()
	roots := x509.NewCertPool()
	roots.AddCert(web.Certificate())
	webHost, mailHost := "example.com", "example.com"
	webAddr, mailAddr := "8.8.8.8:443", "8.8.8.8:465"
	var targets []netip.AddrPort
	lookup := publicLookup
	if private {
		webHost, mailHost = "example.com:8443", "example.com:2465"
		webAddr, mailAddr = "10.0.0.1:8443", "10.0.0.1:2465"
		targets = []netip.AddrPort{netip.MustParseAddrPort(webAddr), netip.MustParseAddrPort(mailAddr)}
		lookup = func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{targets[0].Addr()}, nil
		}
	}
	svc.sender = channelSender{targets: targets, lookup: lookup, roots: roots, timeout: 500 * time.Millisecond, dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		target := web.Listener.Addr().String()
		if address == mailAddr {
			target = listener.Addr().String()
		} else if address != webAddr {
			return nil, Invalid
		}
		return (&net.Dialer{}).DialContext(ctx, network, target)
	}}
	change := func(m ChannelChange) ChannelResult {
		t.Helper()
		r, err := svc.ChangeChannel(ctx, token, m)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	action := func(id int64, name string) ChannelResult {
		return change(ChannelChange{Action: name, ID: id, Confirmed: true})
	}
	for _, kind := range []string{"webhook", "smtp"} {
		for _, scenario := range []struct{ path, reason string }{{"private", ""}, {"reject", "rejected"}, {"timeout", "timeout"}} {
			c := ChannelConfig{Kind: kind, Endpoint: "https://" + webHost + "/" + scenario.path, Secret: "private-token"}
			if kind == "smtp" {
				c.Endpoint = mailHost
				c.Username = "private-user"
				c.Sender = "private@example.com"
				c.Recipient = scenario.path + "@example.com"
			}
			id := change(ChannelChange{Action: "create", ChannelConfig: c}).ID
			r := action(id, "test")
			if r.Reason != scenario.reason || (r.Result == "success") != (scenario.reason == "") {
				t.Fatalf("%s %s: %+v", kind, scenario.path, r)
			}
			if scenario.reason == "" {
				select {
				case msg := <-received:
					if !strings.Contains(msg, "Qishu test") {
						t.Fatal("wrong payload")
					}
				default:
					t.Fatal("not received")
				}
			}
			action(id, "enable")
			if scenario.reason == "timeout" {
				action(id, "disable")
			}
		}
	}
	results, err := svc.SendEnabled(ctx, "private-summary")
	if err != nil || len(results) != 4 {
		t.Fatal(results, err)
	}
	for i, id := range []int64{5, 4, 2, 1} {
		if results[i].ID != id || (results[i].Result == "success") != (i%2 == 1) {
			t.Fatal(results)
		}
	}
	if len(received) != 2 {
		t.Fatal("unexpected delivery count")
	}
	for range 2 {
		if !strings.Contains(<-received, "private-summary") {
			t.Fatal("wrong summary")
		}
	}
	if private {
		// 先试发成功，再变更解析或撤销授权，所有路径都应在连接前停止。
		svc.sender.dial = func(context.Context, string, string) (net.Conn, error) {
			t.Error("unexpected dial")
			return nil, Invalid
		}
		for _, ips := range [][]netip.Addr{{targets[0].Addr(), netip.MustParseAddr("10.0.0.2")}, {netip.MustParseAddr("8.8.8.8")}, nil, {targets[0].Addr()}} {
			if len(ips) == 1 && ips[0] == targets[0].Addr() {
				svc.sender.targets = nil
			}
			svc.sender.lookup = func(context.Context, string, string) ([]netip.Addr, error) { return ips, nil }
			denied, err := svc.SendEnabled(ctx, "blocked")
			if err != nil || len(denied) != 4 {
				t.Fatal(denied, err)
			}
			for _, r := range append(denied, action(1, "test"), action(4, "test")) {
				if r.Result != "failed" || r.Reason != "unavailable" {
					t.Fatal(r)
				}
			}
		}
		return
	}
	action(1, "delete")
	if _, err = svc.ChangeChannel(ctx, token, ChannelChange{Action: "test", ID: 1, Confirmed: true}); err != Missing {
		t.Fatal(err)
	}
	rows, err := svc.Channels(ctx, token)
	if err != nil || len(rows) != 5 {
		t.Fatal(rows, err)
	}
	records, err := svc.Deliveries(ctx, token, 0)
	if err != nil || len(records) != 10 {
		t.Fatal(records, err)
	}
	for i, r := range records {
		if r.Test != (i >= 4) || r.Instance == 0 || r.Test && r.Instance != int64(10-i) {
			t.Fatal(r)
		}
	}
	audit, err := svc.Audit(ctx, token, 0)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal([]any{rows, records, audit, results})
	if strings.Contains(string(b), "private") || strings.Contains(string(b), "example.com") {
		t.Fatal("sensitive channel data")
	}
}

func receiveSMTP(c net.Conn, received chan<- string) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(3 * time.Second))
	r := textproto.NewReader(bufio.NewReader(c))
	fmt.Fprint(c, "220 ready\r\n")
	for {
		line, err := r.ReadLine()
		if err != nil {
			return
		}
		switch {
		case strings.HasPrefix(line, "EHLO "):
			fmt.Fprint(c, "250-test\r\n250 AUTH PLAIN\r\n")
		case line == "AUTH PLAIN "+base64.StdEncoding.EncodeToString([]byte("\x00private-user\x00private-token")):
			fmt.Fprint(c, "235 ok\r\n")
		case strings.HasPrefix(line, "RCPT TO:<reject@"):
			fmt.Fprint(c, "550 private-response\r\n")
		case strings.HasPrefix(line, "RCPT TO:<timeout@"):
			r.ReadLine()
			return
		case strings.HasPrefix(line, "MAIL FROM:"), strings.HasPrefix(line, "RCPT TO:"):
			fmt.Fprint(c, "250 ok\r\n")
		case line == "DATA":
			fmt.Fprint(c, "354 go\r\n")
			msg, err := r.ReadDotBytes()
			if err != nil {
				return
			}
			received <- string(msg)
			fmt.Fprint(c, "250 ok\r\n")
			return
		default:
			fmt.Fprint(c, "500 private-response\r\n")
			return
		}
	}
}

func TestChannelBoundary(t *testing.T) {
	for _, addr := range []string{"127.0.0.1", "169.254.169.254", "10.0.0.1", "::1", "::ffff:192.168.0.1", "100.64.0.1", "64:ff9b::7f00:1", "fe80::1", "fc00::1"} {
		if publicIP(netip.MustParseAddr(addr)) {
			t.Fatal(addr)
		}
	}
	for _, endpoint := range []string{"http://example.com", "https://example.com:22", "https://user@example.com", "https://example.com\r\n"} {
		if (channelSender{}).valid(ChannelConfig{Kind: "webhook", Endpoint: endpoint}) {
			t.Fatal(endpoint)
		}
	}
}

func TestChannelRevokedDuringTrial(t *testing.T) {
	svc, _ := fixture(t)
	svc.policy.Mode = "native"
	token := signedIn(t, svc, "test")
	ctx := t.Context()
	created, err := svc.ChangeChannel(ctx, token, ChannelChange{Action: "create", ChannelConfig: ChannelConfig{Kind: "webhook", Endpoint: "https://example.invalid"}})
	if err != nil {
		t.Fatal(err)
	}
	revoked := make(chan error, 1)
	svc.sender.lookup = publicLookup
	svc.sender.dial = func(context.Context, string, string) (net.Conn, error) {
		revoked <- svc.Logout(ctx, token)
		return nil, Invalid
	}
	test := ChannelChange{Action: "test", Confirmed: true, ID: created.ID}
	if _, err = svc.ChangeChannel(ctx, token, test); err != Unauthorized {
		t.Fatal(err)
	}
	if err = <-revoked; err != nil {
		t.Fatal(err)
	}
	if _, err = svc.ChangeChannel(ctx, token, test); err != Unauthorized {
		t.Fatal(err)
	}
	records, err := svc.Deliveries(ctx, signedIn(t, svc, "test"), 0)
	if err != nil || len(records) != 1 || records[0].Reason != "unavailable" {
		t.Fatal(records, err)
	}
}

func TestChannelMock(t *testing.T) {
	ctx := t.Context()
	svc, _ := fixture(t)
	svc.policy.Mode = "mock"
	token := signedIn(t, svc, "test")
	svc.sender.lookup = publicLookup
	svc.sender.dial = func(context.Context, string, string) (net.Conn, error) {
		t.Error("mock attempted network delivery")
		return nil, Invalid
	}
	for _, cfg := range []ChannelConfig{
		{Kind: "webhook", Endpoint: "https://example.invalid"},
		{Kind: "smtp", Endpoint: "example.invalid", Sender: "from@example.invalid", Recipient: "to@example.invalid"},
	} {
		created, err := svc.ChangeChannel(ctx, token, ChannelChange{Action: "create", ChannelConfig: cfg})
		if err != nil {
			t.Fatal(err)
		}
		for _, action := range []string{"enable", "test"} {
			r, err := svc.ChangeChannel(ctx, token, ChannelChange{Action: action, ID: created.ID, Confirmed: true})
			if err != nil || action == "test" && r != (ChannelResult{created.ID, "suppressed", "unavailable"}) {
				t.Fatal(r, err)
			}
		}
	}
	results, err := svc.SendEnabled(ctx, "synthetic")
	if err != nil || len(results) != 2 {
		t.Fatal(results, err)
	}
	for _, r := range results {
		if r.Result != "suppressed" || r.Reason != "unavailable" {
			t.Fatal(r)
		}
	}
	records, err := svc.Deliveries(ctx, token, 0)
	if err != nil || len(records) != 4 {
		t.Fatal(records, err)
	}
	for _, r := range records {
		if r.Result != "suppressed" || r.Reason != "unavailable" {
			t.Fatal(r)
		}
	}
}

func publicLookup(context.Context, string, string) ([]netip.Addr, error) {
	return []netip.Addr{netip.MustParseAddr("8.8.8.8")}, nil
}

func TestChannelTargetPairs(t *testing.T) {
	s := channelSender{targets: []netip.AddrPort{netip.MustParseAddrPort("10.0.0.1:8443"), netip.MustParseAddrPort("[fd00::1]:465")}}
	for endpoint, want := range map[string]bool{"https://10.0.0.1:8443": true, "https://10.0.0.2:8443": false, "https://10.0.0.1": false, "https://10.0.0.1:465": false, "https://[fd00::1]:465": true, "https://8.8.8.8:465": false, "https://8.8.8.8:8443": false, "https://example.com:0": false, "http://10.0.0.1:8443": false} {
		if s.valid(ChannelConfig{Kind: "webhook", Endpoint: endpoint}) != want {
			t.Error(endpoint)
		}
	}
	for endpoint, want := range map[string]bool{"fd00::1": true, "[fd00::1]:465": true, "[fd00::1]:8443": false, "10.0.0.1:8443": true, "10.0.0.1": false, "8.8.8.8:443": false, "example.com:": false} {
		if s.valid(ChannelConfig{Kind: "smtp", Endpoint: endpoint, Sender: "a@example.com", Recipient: "b@example.com"}) != want {
			t.Error(endpoint)
		}
	}
}
