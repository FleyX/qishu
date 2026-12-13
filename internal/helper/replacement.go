package helper

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"qishu/internal/modules/zfs"
	"time"
)

type replacementFrame struct {
	Owner  string          `json:"owner"`
	Change zfs.Replacement `json:"change"`
}

func Replace(ctx context.Context, q zfs.Replacement, owner string) zfs.ReplacementReport {
	return exchange(ctx, taskFrame{Replacement: &replacementFrame{owner, q}}, zfs.ReplacementReport{Code: "unavailable"}, q.Confirmed, func(r *zfs.ReplacementReport) *string { return &r.Code })
}

type replacementTicket struct {
	owner    string
	expected zfs.Replacement
	version  string
	until    time.Time
}

// 与挂载、检测共用执行槽。票据绑定原请求，防止改盘后借复核唤醒另一块盘。
var replacements = map[string]replacementTicket{}

func (f replacementFrame) apply(ctx context.Context, run func(context.Context, zfs.Replacement) zfs.ReplacementReport) zfs.ReplacementReport {
	now := time.Now()
	for k, v := range replacements {
		if !v.until.After(now) {
			delete(replacements, k)
		}
	}
	q := f.Change
	if q.Confirmed {
		v, ok := replacements[q.Ticket]
		delete(replacements, q.Ticket)
		if !ok || v.owner != f.Owner || v.expected != q {
			return zfs.ReplacementReport{Code: "changed"}
		}
		q.Ticket = v.version
		return run(ctx, q)
	}
	if len(replacements) >= 128 {
		return zfs.ReplacementReport{Code: "unavailable"}
	}
	r := run(ctx, q)
	if r.Code == "preview" {
		var key [32]byte
		rand.Read(key[:])
		q.Ticket = hex.EncodeToString(key[:])
		q.Confirmed = true
		q.PoolID = r.PoolID
		q.Member = r.Member
		replacements[q.Ticket] = replacementTicket{f.Owner, q, r.Ticket, now.Add(2 * time.Minute)}
		r.Ticket = q.Ticket
	}
	return r
}
