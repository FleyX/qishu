package helper_test

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"syscall"
	"testing"
	"time"

	"qishu/internal/config"
	"qishu/internal/database"
	"qishu/internal/helper"
	"qishu/internal/httpapi"
	"qishu/internal/modules/auth"
	"qishu/internal/modules/directories"
	"qishu/internal/modules/network"
)

// 使用真实路由、会话库与 Unix 帧。仅替换特权对端身份及文件来源。
func TestFileStreamHTTP(t *testing.T) {
	ctx := t.Context()
	db, e := database.Open(ctx, t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	s := auth.New(db, config.Config{Mode: "native", DataDir: "/data/panel", IdleSeconds: 7200, LifetimeSeconds: 604800, FailureLimit: 1})
	if e = s.Admin(ctx, "owner", "synthetic", false); e != nil {
		t.Fatal(e)
	}
	token, e := s.Login(ctx, "owner", "synthetic", "loopback")
	if e != nil {
		t.Fatal(e)
	}
	id := strings.Repeat("a", 64)
	s.DirectoryOperation = func(context.Context, directories.Frame) directories.Result {
		return directories.Result{Code: "ok", Proof: id, Next: &directories.Permissions{UID: 123, GID: 456}}
	}
	do := func(q directories.Request) directories.Result {
		r, e := s.Directories(ctx, token, "loopback", "", "", q)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	do(directories.Request{Action: "grant", Path: "/data/docs", User: "owner", Group: "team", Mode: "0750", FileMode: "0640", Confirmed: true, Ticket: strings.Repeat("x", 26)})
	root := do(directories.Request{Action: "roots"}).Roots[0]
	q := directories.Request{Action: "download", Path: root.Path, Revision: root.Revision, Relative: "file", Identity: id, Size: 3}
	raw, _ := json.Marshal(q)
	h := httpapi.New(nil, s, nil, nil, nil, nil, nil, nil, nil, network.Reader{})
	for _, mode := range []string{"slow", "cancel", "short"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			addr := &net.UnixAddr{Name: t.TempDir() + "/s", Net: "unix"}
			l, e := net.ListenUnix("unix", addr)
			if e != nil {
				t.Fatal(e)
			}
			defer l.Close()
			s.FileTransfer = func(ctx context.Context, f directories.Frame, src io.Reader, dst io.Writer, check directories.BeginPublish) directories.Result {
				c, e := net.DialUnix("unix", nil, addr)
				if e != nil {
					t.Fatal(e)
				}
				defer c.Close()
				server, e := l.AcceptUnix()
				if e != nil {
					t.Fatal(e)
				}
				defer server.Close()
				done := make(chan struct{})
				go func() {
					defer close(done)
					defer server.Close()
					server.SetDeadline(time.Now().Add(helper.StreamTimeoutForTest))
					kind, body, e := helper.ReadStreamFrameForTest(server)
					var header helper.StreamHeaderForTest
					if e != nil || kind != "transfer" || json.Unmarshal(body, &header) != nil || !header.Frame.Valid() || header.Frame != f {
						t.Error("frame")
						return
					}
					server.SetDeadline(header.Deadline)
					server.Write([]byte{1})
					io.WriteString(server, "ab")
					switch mode {
					case "slow":
						time.Sleep(helper.StreamTimeoutForTest + 100*time.Millisecond)
						server.Write([]byte{'c', 1})
					case "cancel":
						cancel()
						server.SetReadDeadline(time.Now().Add(time.Second))
						// 取消时客户端可能仍有未读字节，内核可返回连接重置。
						if _, err := server.Read(make([]byte, 1)); err != io.EOF && !errors.Is(err, syscall.ECONNRESET) {
							t.Errorf("disconnect: %v", err)
						}
					}
				}()
				r := helper.StreamConnForTest(ctx, c, f, src, dst, check)
				<-done
				return r
			}
			req := httptest.NewRequestWithContext(ctx, "POST", "http://example.test/api/transfer", nil)
			req.Header.Set("Origin", "http://example.test")
			req.Header.Set("Content-Type", "application/octet-stream")
			req.Header.Set("X-CSRF-Token", fmt.Sprintf("%x", sha256.Sum256([]byte("csrf:"+token))))
			req.Header.Set("X-Qishu-Transfer", url.PathEscape(string(raw)))
			req.AddCookie(&http.Cookie{Name: "qishu", Value: token})
			w := httptest.NewRecorder()
			var aborted bool
			func() {
				defer func() {
					if x := recover(); x == http.ErrAbortHandler {
						aborted = true
					} else if x != nil {
						panic(x)
					}
				}()
				h.ServeHTTP(w, req)
			}()
			if mode == "slow" {
				if aborted || w.Code != 200 || w.Body.String() != "abc" {
					t.Fatal(w.Code, w.Body.String())
				}
			} else if !aborted && w.Code == 200 || w.Body.Len() == 3 {
				t.Fatal(w.Code, w.Body.String())
			}
		})
	}
}
