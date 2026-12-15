package helper

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/json/v2"
	"io"
	"net"
	"qishu/internal/modules/directories"
	"time"
)

const transferLimit = 24 * time.Hour

type streamHeader struct {
	Frame    directories.Frame
	Deadline time.Time
}

func readTransfer(r *bufio.Reader) (string, []byte, error) {
	r.ReadByte()
	var n uint32
	if binary.Read(r, binary.BigEndian, &n) != nil || n == 0 || n > frameLimit {
		return "", nil, io.ErrUnexpectedEOF
	}
	b := make([]byte, n)
	_, err := io.ReadFull(r, b)
	return "transfer", b, err
}

// 等待就绪字节后才能发送正文，首帧读取不会吞掉正文。设备槽交由传输持有，主循环仍可处理诊断。
func (e endpoint) startTransfer(parent context.Context, c *net.UnixConn, b []byte) bool {
	var h streamHeader
	if e.owner != 0 || json.Unmarshal(b, &h, json.RejectUnknownMembers(true)) != nil || !h.Frame.Valid() || !e.currentWeb() {
		return false
	}
	q := h.Frame.Query
	if !(q.Action == "upload" && q.Confirmed || q.Action == "download") || time.Until(h.Deadline) <= 0 || time.Until(h.Deadline) > transferLimit || c.SetDeadline(h.Deadline) != nil {
		return false
	}
	select {
	case diskSlot <- struct{}{}:
	default:
		return false
	}
	go func() {
		defer func() { <-diskSlot; c.Close() }()
		ctx, cancel := context.WithDeadline(parent, h.Deadline)
		defer cancel()
		stop := context.AfterFunc(ctx, func() { c.Close() })
		defer stop()
		go watchSearch(ctx, c, cancel)
		if _, err := c.Write([]byte{1}); err != nil {
			return
		}
		r := directoryManager.Transfer(ctx, h.Frame, uploadSource(c, q.Size), c)
		if q.Action == "download" {
			if r.Code == "ok" {
				c.Write([]byte{1})
			}
			return
		}
		b, _ := json.Marshal(r)
		c.Write(b)
	}()
	return true
}

func Transfer(ctx context.Context, f directories.Frame, src io.Reader, dst io.Writer, authorize directories.BeginPublish) directories.Result {
	fail := directories.Result{Code: "unavailable"}
	conn, err := (&net.Dialer{Timeout: timeout}).DialContext(ctx, "unix", socket)
	if err != nil {
		return fail
	}
	c := conn.(*net.UnixConn)
	defer c.Close()
	if !peer(c, 0) {
		return fail
	}
	return streamConn(ctx, c, f, src, dst, authorize)
}
func streamConn(ctx context.Context, c *net.UnixConn, f directories.Frame, src io.Reader, dst io.Writer, authorize directories.BeginPublish) directories.Result {
	fail := directories.Result{Code: "unavailable"}
	deadline := time.Now().Add(transferLimit)
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	b, err := json.Marshal(streamHeader{f, deadline})
	if err != nil || len(b) > frameLimit || c.SetDeadline(time.Now().Add(38*time.Second)) != nil {
		return fail
	}
	if _, err = c.Write(append(binary.BigEndian.AppendUint32([]byte{'T'}, uint32(len(b))), b...)); err != nil {
		return fail
	}
	return transferBody(ctx, c, deadline, f.Query, src, dst, authorize)
}

func transferBody(ctx context.Context, c *net.UnixConn, deadline time.Time, q directories.Request, src io.Reader, dst io.Writer, authorize directories.BeginPublish) directories.Result {
	fail := directories.Result{Code: "unavailable"}
	var err error
	var b []byte
	var mark [1]byte
	if _, err = io.ReadFull(c, mark[:]); err != nil || mark[0] != 1 || c.SetDeadline(deadline) != nil {
		return fail
	}
	if q.Action == "download" {
		if _, err = io.CopyN(dst, c, q.Size); err != nil {
			return fail
		}
		if _, err = io.ReadFull(c, mark[:]); err != nil || mark[0] != 1 {
			return fail
		}
		return directories.Result{Code: "ok"}
	}
	fail.Code = "unknown"
	if n, err := io.Copy(c, io.LimitReader(src, q.Size+1)); err != nil || n != q.Size || ctx.Err() != nil {
		return fail
	}
	if _, err = c.Write([]byte{1}); err != nil {
		return fail
	}
	reader := bufio.NewReader(c)
	if first, e := reader.Peek(1); e != nil {
		return fail
	} else if first[0] == 'V' {
		reader.ReadByte()
		release := authorize()
		if release == nil {
			return fail
		}
		defer func() {
			if release != nil {
				release()
			}
		}()
		// 即使 Helper 卡在发布系统调用，撤权也只等待有限时间。超时视为结果未知。
		publishDeadline := time.Now().Add(5 * time.Second)
		if deadline.Before(publishDeadline) {
			publishDeadline = deadline
		}
		if ctx.Err() != nil || c.SetDeadline(publishDeadline) != nil {
			return fail
		}
		if _, err = c.Write([]byte{1}); err != nil || c.CloseWrite() != nil {
			return fail
		}
		if next, e := reader.Peek(1); e == nil && next[0] == 'D' {
			reader.ReadByte()
			release()
			release = nil
			if c.SetDeadline(deadline) != nil {
				return fail
			}
		}
	}
	b, err = io.ReadAll(io.LimitReader(reader, frameLimit+1))
	var r directories.Result
	if err != nil || len(b) > frameLimit || json.Unmarshal(b, &r) != nil || r.Code == "" {
		return fail
	}
	return r
}

type endMarker struct{ io.Reader }

func (m *endMarker) Read([]byte) (int, error) {
	var b [1]byte
	_, e := io.ReadFull(m.Reader, b[:])
	if e != nil || b[0] != 1 {
		return 0, io.ErrUnexpectedEOF
	}
	return 0, io.EOF
}

func uploadSource(c *net.UnixConn, size int64) *directories.UploadStream {
	// 仅在 Web 核实完整 HTTP 正文后才接收结束标记，断开本身不能代表提交。
	return &directories.UploadStream{
		Published: func() { c.Write([]byte{'D'}) },
		Reader:    io.MultiReader(io.LimitReader(c, size), &endMarker{c}),
		Authorize: func() bool {
			if _, err := c.Write([]byte{'V'}); err != nil {
				return false
			}
			b, e := io.ReadAll(io.LimitReader(c, 2))
			return e == nil && len(b) == 1 && b[0] == 1 && !searchDisconnected(c)
		},
	}
}
