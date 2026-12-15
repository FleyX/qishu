package helper

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"qishu/internal/modules/zfs"
	"reflect"
	"time"
)

type poolCreationFrame struct {
	Owner  string           `json:"owner"`
	Change zfs.PoolCreation `json:"change"`
}

func CreatePool(ctx context.Context, q zfs.PoolCreation, owner string, approve func(context.Context) time.Time) zfs.CreationReport {
	if !q.Confirmed {
		approve = nil
	}
	return exchangeWithApproval(ctx, taskFrame{PoolCreation: &poolCreationFrame{owner, q}}, zfs.CreationReport{Code: "unavailable"}, q.Confirmed, func(r *zfs.CreationReport) *string { return &r.Code }, approve)
}

type poolCreationTicket struct {
	owner    string
	expected zfs.PoolCreation
	version  string
	until    time.Time
}

// 与挂载、检测共用执行槽。票据绑定原请求，防止改盘后借复核唤醒另一块盘。
var poolCreations = map[string]poolCreationTicket{}

func (f poolCreationFrame) apply(ctx context.Context, run func(context.Context, zfs.PoolCreation) zfs.CreationReport) zfs.CreationReport {
	now := time.Now()
	for k, v := range poolCreations {
		if !v.until.After(now) {
			delete(poolCreations, k)
		}
	}
	q := f.Change
	if q.Confirmed {
		v, ok := poolCreations[q.Ticket]
		delete(poolCreations, q.Ticket)
		if !ok || v.owner != f.Owner || !reflect.DeepEqual(v.expected, q) {
			return zfs.CreationReport{Code: "changed"}
		}
		q.Ticket = v.version
		ctx, cancel := context.WithDeadline(ctx, v.until)
		defer cancel()
		return run(ctx, q)
	}
	if len(poolCreations) >= 128 {
		return zfs.CreationReport{Code: "unavailable"}
	}
	r := run(ctx, q)
	if r.Code == "preview" {
		var key [32]byte
		rand.Read(key[:])
		q.Ticket = hex.EncodeToString(key[:])
		q.Confirmed = true
		q.Check = r.Check

		poolCreations[q.Ticket] = poolCreationTicket{f.Owner, q, r.Ticket, now.Add(2 * time.Minute)}
		r.Ticket = q.Ticket
	}
	return r
}

// 确认建池、导入或导出时需要保留写端。长度前缀使首帧读取不依赖 EOF。
func poolConfirmation(body []byte) []byte {
	return append(binary.BigEndian.AppendUint32([]byte{'P'}, uint32(len(body))), body...)
}

func readPoolConfirmation(r *bufio.Reader) (string, []byte, error) {
	var header [5]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return "", nil, err
	}
	n := binary.BigEndian.Uint32(header[1:])
	if n == 0 || n > frameLimit {
		return "", nil, errors.New("建池确认长度无效")
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil || r.Buffered() != 0 {
		return "", nil, errors.New("建池确认帧无效")
	}
	return "poolConfirm", b, nil
}

func answerPoolChallenge(ctx context.Context, c *net.UnixConn, approve func(context.Context) time.Time) io.Reader {
	r := bufio.NewReader(c)
	first, err := r.Peek(1)
	if err != nil {
		return nil
	}
	// 票据失效或设备复核失败时，直接接收最终报告。
	if first[0] == '{' {
		return r
	}
	var challenge [33]byte
	if first[0] != '?' {
		return nil
	}
	if _, err := io.ReadFull(r, challenge[:]); err != nil {
		return nil
	}
	until := approve(ctx)
	if ctx.Err() != nil {
		return nil
	}
	if time.Now().Before(until) {
		if _, err := c.Write(binary.BigEndian.AppendUint64(challenge[1:], uint64(until.UnixNano()))); err != nil {
			return nil
		}
	}
	if c.CloseWrite() != nil {
		return nil
	}
	return r
}

func poolApproval(c *net.UnixConn) func(context.Context) func() bool {
	return func(ctx context.Context) func() bool {
		deadline, ok := ctx.Deadline()
		if !ok || ctx.Err() != nil || c.SetReadDeadline(deadline) != nil {
			return nil
		}
		// 随机挑战阻止预发核准，半关闭后不再接受其他指令。
		var challenge [33]byte
		challenge[0] = '?'
		rand.Read(challenge[1:])
		if _, err := c.Write(challenge[:]); err != nil {
			return nil
		}
		reply, err := io.ReadAll(io.LimitReader(c, 41))
		if err != nil || len(reply) != 40 || !bytes.Equal(reply[:32], challenge[1:]) {
			return nil
		}
		until := time.Unix(0, int64(binary.BigEndian.Uint64(reply[32:])))
		return func() bool { return !searchDisconnected(c) && time.Now().Before(until) }
	}
}
