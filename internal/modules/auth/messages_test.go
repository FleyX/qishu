package auth

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"qishu/internal/modules/disks"
)

func TestMessageChannels(t *testing.T) {
	for _, tc := range []struct {
		kind               string
		route              Route
		accepted, rejected string
	}{
		{"wecom", Route{WeCom: true}, `{"errcode":0}`, `{"errcode":93000}`},
		{"dingtalk", Route{DingTalk: true}, `{"errcode":0}`, `{"errcode":310000}`},
		{"feishu", Route{Feishu: true}, `{"code":0,"StatusCode":0}`, `{"code":19001,"StatusCode":0}`},
		{"telegram", Route{Telegram: true}, `{"ok":true,"result":{"message_id":1}}`, `{"ok":false,"error_code":400}`},
		{"bark", Route{Bark: true}, `{"code":200}`, `{"code":400}`},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			ctx := t.Context()
			s, now := fixture(t)
			s.policy.Mode = "native"
			token := signedIn(t, s, "test")
			replies := make(chan string, 10)
			received := make(chan string, 10)
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.Header.Get("Authorization") != "" || r.URL.Path != "/synthetic-token" || r.Header.Get("Content-Type") != "application/json" {
					t.Error("invalid request")
				}
				var msg struct {
					MsgType string          `json:"msgtype"`
					Type    string          `json:"msg_type"`
					Text    json.RawMessage `json:"text"`
					Content struct{ Text string }
					Body    string
					Key     string `json:"device_key"`
					Chat    string `json:"chat_id"`
				}
				if json.NewDecoder(r.Body).Decode(&msg) != nil {
					t.Error("invalid JSON")
				}
				var summary string
				switch tc.kind {
				case "wecom", "dingtalk":
					var text struct{ Content string }
					if msg.MsgType != "text" || json.Unmarshal(msg.Text, &text) != nil {
						t.Error("wrong text")
					}
					summary = text.Content
				case "feishu":
					if msg.Type != "text" {
						t.Error("wrong type")
					}
					summary = msg.Content.Text
				case "telegram":
					if msg.Chat != "synthetic-chat" || json.Unmarshal(msg.Text, &summary) != nil {
						t.Error("wrong recipient")
					}
				case "bark":
					if msg.Key != "synthetic-key" {
						t.Error("wrong device")
					}
					summary = msg.Body
				}
				received <- summary
				select {
				case reply := <-replies:
					if reply == "timeout" {
						w.WriteHeader(200)
						w.(http.Flusher).Flush()
						<-r.Context().Done()
						return
					}
					io.WriteString(w, reply)
				default:
					t.Error("unexpected delivery")
				}
			}))
			defer server.Close()
			roots := x509.NewCertPool()
			roots.AddCert(server.Certificate())
			target := netip.MustParseAddrPort("10.0.0.1:8443")
			s.sender = channelSender{roots: roots, timeout: 500 * time.Millisecond, lookup: func(context.Context, string, string) ([]netip.Addr, error) { return []netip.Addr{target.Addr()}, nil }, dial: func(ctx context.Context, network, address string) (net.Conn, error) {
				if address != target.String() {
					return nil, Invalid
				}
				return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
			}}
			c := ChannelConfig{Kind: tc.kind, Endpoint: "https://example.com:8443/synthetic-token"}
			if tc.kind == "telegram" {
				c.Recipient = "synthetic-chat"
			}
			if tc.kind == "bark" {
				c.Secret = "synthetic-key"
			}
			if s.sender.valid(c) {
				t.Fatal("unauthorized target")
			}
			s.sender.targets = []netip.AddrPort{target}
			change := func(m ChannelChange) ChannelResult {
				t.Helper()
				result, err := s.ChangeChannel(ctx, token, m)
				if err != nil {
					t.Fatal(err)
				}
				return result
			}
			id := change(ChannelChange{Action: "create", ChannelConfig: c}).ID
			trial := ChannelChange{Action: "test", Confirmed: true, ID: id}
			for _, v := range []struct{ reply, reason string }{{tc.accepted, ""}, {tc.rejected, "rejected"}, {"{}", "unavailable"}, {"timeout", "timeout"}} {
				replies <- v.reply
				r := change(trial)
				if r.Reason != v.reason || (r.Result == "success") != (v.reason == "") || len(received) != 1 || <-received != "Qishu test" {
					t.Fatalf("expected reason %q, got %+v, received %d", v.reason, r, len(received))
				}
			}
			change(ChannelChange{Action: "enable", Confirmed: true, ID: id})
			p := defaultAlerts()
			p.Rules["smart"] = AlertRule{Enabled: true, Level: "warning"}
			p.Routes["warning"] = tc.route
			if err := s.ChangeAlerts(ctx, token, p); err != nil {
				t.Fatal(err)
			}
			emit := func(state string) {
				t.Helper()
				*now = now.Add(time.Second)
				at := now.UnixMilli()
				if err := s.smartAlert(ctx, disks.Check{Name: "sda", Fingerprint: strings.Repeat("a", 64), Ticket: "ticket", Confirmed: true}, disks.Result{Code: "ok", Sequence: "1", Reading: &disks.Reading{At: at, State: state}}, at-1000); err != nil {
					t.Fatal(err)
				}
				if err := s.drainAlerts(ctx); err != nil {
					t.Fatal(err)
				}
			}
			replies <- tc.rejected
			replies <- tc.accepted
			emit("bad")
			emit("bad")
			emit("good")
			p.Revision++
			p.Start = now.Add(-time.Hour).Format("15:04")
			p.End = now.Add(time.Hour).Format("15:04")
			if err := s.ChangeAlerts(ctx, token, p); err != nil {
				t.Fatal(err)
			}
			emit("bad")
			s.sender.targets = nil
			if r := change(trial); r.Reason != "unavailable" {
				t.Fatal(r)
			}
			rows, err := s.Deliveries(ctx, token, 0)
			if err != nil || len(rows) != 9 || rows[1].Suppression != "quiet" || rows[2].Result != "success" || rows[3].Suppression != "repeat" || rows[4].Reason != "rejected" || rows[5].Reason != "timeout" {
				t.Fatal(rows, err)
			}
			if len(received) != 2 || <-received != rows[4].Summary || <-received != rows[2].Summary || !strings.Contains(rows[2].Summary, "恢复") {
				t.Fatal("wrong alert messages")
			}
			for i, row := range rows {
				if row.Instance != id || row.Channel != tc.kind || row.Test != (i == 0 || i >= 5) {
					t.Fatal(row)
				}
			}
			b, _ := json.Marshal(rows)
			if strings.Contains(string(b), "synthetic") {
				t.Fatal("credential leak")
			}
		})
	}
}

func TestAmbiguousReceipt(t *testing.T) {
	for _, body := range []string{`{}`, `{"errcode":null}`, `{"errcode":1,"errcode":0}`, `{"errcode":0}{}`, `{"ErrCode":0}`} {
		if receipt("wecom", []byte(body)) == "" {
			t.Fatal(body)
		}
	}
	for _, body := range []string{`{"ok":true}`, `{"ok":true,"result":{"message_id":0}}`, `{"ok":true,"result":{"message_id":0,"message_id":1}}`, `{"ok":true,"error_code":400,"result":{"message_id":1}}`} {
		if receipt("telegram", []byte(body)) == "" {
			t.Fatal(body)
		}
	}
	if receipt("feishu", []byte(`{"code":0,"StatusCode":1}`)) == "" {
		t.Fatal("ambiguous response")
	}
}

func TestMessageReceiptDeadline(t *testing.T) {
	expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	for _, tc := range []struct {
		ctx        context.Context
		body, want string
	}{
		{t.Context(), "", "unavailable"}, {expired, "", "timeout"},
		{expired, `{"errcode":`, "timeout"}, {expired, `{"errcode":0}`, ""},
		{expired, `{"errcode":1}`, "rejected"},
	} {
		if got := readReceipt(tc.ctx, "wecom", strings.NewReader(tc.body)); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}
