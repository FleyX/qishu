package zfs

import (
	"context"
	"crypto/rand"
	"encoding/json/v2"
	"fmt"
	"strings"
	"sync"
	"time"
)

// 预留确认报告、只读清单、加密封装和帧头的空间。检查实际编码字节，不能按行数推算。
const DeleteManifestLimit = 128 << 10

type DeleteFrame struct {
	DeleteRequest
	Owner string `json:"owner"`
}

func (f DeleteFrame) Valid() bool {
	return len(f.Owner) == 64 && strings.Trim(f.Owner, "0123456789abcdef") == "" && f.DeleteRequest.Valid()
}

type deleteGrant struct {
	owner, name, revision string
	recursive             bool
	expires               time.Time
}
type DeleteGrants struct {
	mu      sync.Mutex
	tickets map[string]deleteGrant
}

func (g *DeleteGrants) issue(f DeleteFrame, revision string, now time.Time) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.tickets == nil {
		g.tickets = map[string]deleteGrant{}
	}
	for id, t := range g.tickets {
		if !now.Before(t.expires) {
			delete(g.tickets, id)
		}
	}
	if len(g.tickets) >= 512 {
		return ""
	}
	var nonce [32]byte
	rand.Read(nonce[:])
	key := fmt.Sprintf("%x", nonce)
	g.tickets[key] = deleteGrant{f.Owner, f.Name, revision, f.Recursive, now.Add(2 * time.Minute)}
	return key
}
func (g *DeleteGrants) consume(f DeleteFrame, now time.Time) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	t, ok := g.tickets[f.Version]
	if !ok || t.owner != f.Owner {
		return ""
	}
	// 已受理的确认即使执行失败，也不得拿同一授权重试。
	delete(g.tickets, f.Version)
	if !now.Before(t.expires) || t.name != f.Name || t.recursive != f.Recursive {
		return ""
	}
	return t.revision
}
func (g *DeleteGrants) Run(ctx context.Context, f DeleteFrame) DeleteResult {
	if !f.Valid() {
		return DeleteResult{Code: "invalid"}
	}
	q := f.DeleteRequest
	if q.Confirmed {
		q.Version = g.consume(f, time.Now())
		if q.Version == "" {
			return DeleteResult{Code: "expired"}
		}
	}
	result := runDelete(ctx, q, inspectDelete, destroy)
	if result.Code == "preview" {
		result.Version = g.issue(f, result.Version, time.Now())
		if result.Version == "" {
			return DeleteResult{Code: "unavailable"}
		}
	}
	return result
}
func fitsDeleteFrame(r DeleteResult) bool {
	b, err := json.Marshal(r)
	return err == nil && len(b) <= DeleteManifestLimit
}
