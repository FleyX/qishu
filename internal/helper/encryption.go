package helper

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"time"

	"qishu/internal/modules/zfs"
)

type keyChangeFrame struct {
	Owner      string        `json:"owner"`
	Passphrase string        `json:"passphrase,omitempty"`
	Change     zfs.KeyChange `json:"change"`
}

func ManageKeys(ctx context.Context, q zfs.KeyChange, owner, secret string, approve func(context.Context) time.Time) zfs.KeyReport {
	if !q.Confirmed {
		approve = nil
	}
	return exchangeWithApproval(ctx, taskFrame{KeyChange: &keyChangeFrame{owner, secret, q}}, zfs.KeyReport{Code: "unavailable"}, q.Confirmed, func(r *zfs.KeyReport) *string { return &r.Code }, approve)
}

type keyChangeTicket struct {
	owner    string
	expected zfs.KeyChange
	version  string
	until    time.Time
}

// 与挂载、检测共用执行槽。票据绑定原请求，口令不进入票据。
var keyChanges = map[string]keyChangeTicket{}

func (f keyChangeFrame) apply(ctx context.Context, run func(context.Context, zfs.KeyChange) zfs.KeyReport) zfs.KeyReport {
	now := time.Now()
	for k, v := range keyChanges {
		if !v.until.After(now) {
			delete(keyChanges, k)
		}
	}
	q := f.Change
	if q.Confirmed {
		v, ok := keyChanges[q.Ticket]
		delete(keyChanges, q.Ticket)
		if !ok || v.owner != f.Owner || v.expected != q {
			return zfs.KeyReport{Code: "changed"}
		}
		q.Ticket = v.version
		ctx, cancel := context.WithDeadline(ctx, v.until)
		defer cancel()
		return run(ctx, q)
	}
	if q.Mode != "status" && len(keyChanges) >= 128 {
		return zfs.KeyReport{Code: "unavailable"}
	}
	r := run(ctx, q)
	if r.Code == "preview" {
		var key [32]byte
		rand.Read(key[:])
		q.Ticket = hex.EncodeToString(key[:])
		q.Confirmed = true

		keyChanges[q.Ticket] = keyChangeTicket{f.Owner, q, r.Ticket, now.Add(2 * time.Minute)}
		r.Ticket = q.Ticket
	}
	return r
}
