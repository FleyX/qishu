package helper

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"qishu/internal/modules/zfs"
	"time"
)

type transferFrame struct {
	Owner  string       `json:"owner"`
	Change zfs.Transfer `json:"change"`
}

func TransferPool(ctx context.Context, q zfs.Transfer, owner string, approve func(context.Context) time.Time) zfs.TransferReport {
	if !q.Confirmed {
		approve = nil
	}
	return exchangeWithApproval(ctx, taskFrame{Transfer: &transferFrame{owner, q}}, zfs.TransferReport{Code: "unavailable"}, q.Confirmed, func(r *zfs.TransferReport) *string { return &r.Code }, approve)
}

type transferTicket struct {
	owner    string
	expected zfs.Transfer
	version  string
	until    time.Time
}

// 与挂载、检测共用执行槽。票据绑定原请求，防止改池后借复核唤醒另一块盘。
var transfers = map[string]transferTicket{}

func (f transferFrame) apply(ctx context.Context, run func(context.Context, zfs.Transfer) zfs.TransferReport) zfs.TransferReport {
	now := time.Now()
	for k, v := range transfers {
		if !v.until.After(now) {
			delete(transfers, k)
		}
	}
	q := f.Change
	if q.Confirmed {
		v, ok := transfers[q.Ticket]
		delete(transfers, q.Ticket)
		if !ok || v.owner != f.Owner || v.expected != q {
			return zfs.TransferReport{Code: "changed"}
		}
		q.Ticket = v.version
		ctx, cancel := context.WithDeadline(ctx, v.until)
		defer cancel()
		return run(ctx, q)
	}
	if len(transfers) >= 128 {
		return zfs.TransferReport{Code: "unavailable"}
	}
	r := run(ctx, q)
	if r.Code == "preview" {
		var key [32]byte
		rand.Read(key[:])
		q.Ticket = hex.EncodeToString(key[:])
		q.Confirmed = true

		transfers[q.Ticket] = transferTicket{f.Owner, q, r.Ticket, now.Add(2 * time.Minute)}
		r.Ticket = q.Ticket
	}
	return r
}
