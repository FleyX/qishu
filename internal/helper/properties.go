package helper

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"time"

	"qishu/internal/modules/zfs"
)

type datasetTicket struct {
	version, owner string
	basis          zfs.Baseline
	until          time.Time
}
type tickets map[string]datasetTicket

// 所有访问均持有 diskSlot。确认一次即消费，过期或 Helper 重启后只能重新预览。
var datasetTickets = tickets{}

func (g tickets) apply(ctx context.Context, d datasetFrame, run func(context.Context, zfs.Change, string) zfs.Report) zfs.Report {
	now := time.Now()
	for k, v := range g {
		if !v.until.After(now) {
			delete(g, k)
		}
	}
	if d.Change.Confirmed {
		key := d.Change.Version
		prior, ok := g[key]
		delete(g, key)
		if !ok || prior.owner != d.Owner {
			return zfs.Report{Code: "changed"}
		}
		d.Change.Version = prior.version
		r := run(ctx, d.Change, d.Owner)
		if r.Code == "changed" {
			switch {
			case prior.basis.Pool != r.Baseline.Pool:
				r.Code = "poolChanged"
			case prior.basis.Parent != r.Baseline.Parent:
				r.Code = "parentChanged"
			case prior.basis.Target != r.Baseline.Target:
				r.Code = "targetChanged"
			case prior.basis.Tree != r.Baseline.Tree:
				r.Code = "treeChanged"
			}
		}
		return r
	}
	if len(g) >= 128 {
		return zfs.Report{Code: "unavailable"}
	}
	r := run(ctx, d.Change, d.Owner)
	if r.Code == "preview" {
		var key [32]byte
		rand.Read(key[:])
		token := hex.EncodeToString(key[:])
		g[token] = datasetTicket{r.Version, d.Owner, r.Baseline, now.Add(2 * time.Minute)}
		r.Version = token
	}
	return r
}
