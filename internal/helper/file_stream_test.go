package helper

import (
	"context"
	"io"
	"net"
	"qishu/internal/modules/directories"
	"strings"
	"testing"
	"time"
)

func TestTransferHandshake(t *testing.T) {
	for _, mode := range []string{"complete", "empty", "short", "long", "revoked", "interrupted"} {
		t.Run(mode, func(t *testing.T) {
			addr := &net.UnixAddr{Name: t.TempDir() + "/stream", Net: "unix"}
			l, e := net.ListenUnix("unix", addr)
			if e != nil {
				t.Fatal(e)
			}
			defer l.Close()
			c, e := net.DialUnix("unix", nil, addr)
			if e != nil {
				t.Fatal(e)
			}
			defer c.Close()
			server, e := l.AcceptUnix()
			if e != nil {
				t.Fatal(e)
			}
			deadline := time.Now().Add(3 * time.Second)
			server.SetDeadline(deadline)
			c.SetDeadline(deadline)
			body := strings.Repeat("0123456789", 100000)
			if mode == "empty" {
				body = ""
			}
			q := directories.Request{Action: "upload", Size: int64(len(body))}
			committed := make(chan bool, 1)
			unlocked := make(chan struct{})
			go func() {
				defer server.Close()
				server.Write([]byte{1})
				src := uploadSource(server, q.Size)
				n, err := io.Copy(io.Discard, src)
				ok := err == nil && n == q.Size && src.Authorize()
				committed <- ok
				if ok {
					src.Published()
					// 响应和后续复核不能成为释放撤权锁的前提。
					select {
					case <-unlocked:
					case <-time.After(time.Second):
						t.Error("publication lock held until final response")
						return
					}
					if mode != "interrupted" {
						io.WriteString(server, `{"code":"ok"}`)
					}
				}
			}()
			if mode == "short" {
				body = body[:len(body)-1]
			}
			if mode == "long" {
				body += "!"
			}
			released := 0
			r := transferBody(context.Background(), c, deadline, q, strings.NewReader(body), nil, func() func() {
				if mode == "revoked" {
					return nil
				}
				return func() { released++; close(unlocked) }
			})
			c.Close()
			success := mode == "complete" || mode == "empty"
			published := success || mode == "interrupted"
			if <-committed != published || (released == 1) != published || (r.Code == "ok") != success {
				t.Fatal(r.Code, released)
			}
		})
	}
}

// 仅向外部联验包开放已连接的合成套接字，避免生产入口绕过对端校验。
var StreamConnForTest = streamConn
var ReadStreamFrameForTest = readFrame

type StreamHeaderForTest = streamHeader

const StreamTimeoutForTest = timeout
