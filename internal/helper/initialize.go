package helper

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"qishu/internal/modules/disks"
	"time"
)

type initializationFrame struct {
	Owner  string               `json:"owner"`
	Change disks.Initialization `json:"change"`
}

func Initialize(ctx context.Context, q disks.Initialization, owner string) disks.InitReport {
	return exchange(ctx, taskFrame{Initialization: &initializationFrame{owner, q}}, disks.InitReport{Code: "unavailable"}, q.Confirmed, func(r *disks.InitReport) *string { return &r.Code })
}

type initializationTicket struct {
	owner    string
	expected disks.Initialization
	version  string
	until    time.Time
}

// 与挂载、检测共用执行槽。票据绑定原请求，防止改盘后借复核唤醒另一块盘。
var initializations = map[string]initializationTicket{}

func (f initializationFrame) apply(ctx context.Context, run func(context.Context, disks.Initialization) disks.InitReport) disks.InitReport {
	now := time.Now()
	for k, v := range initializations {
		if !v.until.After(now) {
			delete(initializations, k)
		}
	}
	q := f.Change
	if q.Confirmed {
		v, ok := initializations[q.Ticket]
		delete(initializations, q.Ticket)
		if !ok || v.owner != f.Owner || v.expected != q {
			return disks.InitReport{Code: "changed"}
		}
		q.Ticket = v.version
		ctx, cancel := context.WithDeadline(ctx, v.until)
		defer cancel()
		return run(ctx, q)
	}
	if len(initializations) >= 128 {
		return disks.InitReport{Code: "unavailable"}
	}
	r := run(ctx, q)
	if r.Code == "preview" {
		var key [32]byte
		rand.Read(key[:])
		q.Ticket = hex.EncodeToString(key[:])
		q.Confirmed = true

		initializations[q.Ticket] = initializationTicket{f.Owner, q, r.Ticket, now.Add(2 * time.Minute)}
		r.Ticket = q.Ticket
	}
	return r
}
