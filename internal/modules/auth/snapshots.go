package auth

import (
	"context"
	"crypto/rand"
	"qishu/internal/database/schema"
	"qishu/internal/modules/tasks"
	"qishu/internal/modules/zfs"
	"time"
)

type SnapshotWake struct {
	Pool      string `json:"pool"`
	Ticket    string `json:"ticket"`
	AllowWake bool   `json:"allowWake"`
}
type snapshotGrant struct {
	session string
	target  zfs.SnapshotPool
	until   time.Time
}

// 票据仅存于进程内，刷新替换同一会话的旧票据。读取前消费，失败也不重放。
func (s *Service) snapshotAccess(token string, q *SnapshotWake, skipped []zfs.SnapshotPool) (zfs.SnapshotPool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now, session := s.now(), digest(token)
	if q == nil {
		delete(s.snapshotActions, session)
	}
	for k, v := range s.snapshotTickets {
		if !now.Before(v.until) || q == nil && v.session == session {
			delete(s.snapshotTickets, k)
		}
	}
	if q != nil {
		g, ok := s.snapshotTickets[q.Ticket]
		if !ok || g.session != session || !q.AllowWake || q.Pool != g.target.Pool {
			return zfs.SnapshotPool{}, Invalid
		}
		delete(s.snapshotTickets, q.Ticket)
		return g.target, nil
	}
	if s.snapshotTickets == nil {
		s.snapshotTickets = make(map[string]snapshotGrant)
	}
	for i, p := range skipped {
		ticket := rand.Text()
		s.snapshotTickets[ticket] = snapshotGrant{session, p, now.Add(2 * time.Minute)}
		skipped[i].Ticket = ticket
	}
	return zfs.SnapshotPool{}, nil
}

func (s *Service) Snapshots(ctx context.Context, token string, q *SnapshotWake, read zfs.SnapshotReader) (out zfs.Snapshots, err error) {
	e := event{"?", "readSnapshots", "-"}
	if q != nil {
		defer s.failed(ctx, &e, &err)
	}
	user, err := s.Observe(ctx, token, false)
	if err != nil {
		return out, err
	}
	e.actor = user.Username
	admin := user.Role == "admin"
	db := schema.New(s.db)
	var target zfs.SnapshotPool
	if q != nil {
		if !admin {
			return out, Forbidden
		}
		target, err = s.snapshotAccess(token, q, nil)
		if err != nil {
			return out, err
		}
		e.target = target.Pool
		if err = s.record(ctx, db, e, "pending"); err != nil {
			return out, err
		}
	}
	if admin && q == nil {
		// 列表读取本身可能失败，开始刷新时就撤销旧授权。
		_, _ = s.snapshotAccess(token, nil, nil)
	}
	out, err = read(ctx, target, func() error { _, err := s.Observe(ctx, token, true); return err })
	if err != nil {
		return out, err
	}
	if out.Mode == "native" && len(out.Items) > 0 {
		rows, err := db.SnapshotEvidence(ctx)
		if err != nil {
			return out, err
		}
		records := map[string]string{}
		for _, r := range rows {
			if old := records[r.Target]; old != "" && old != r.Action {
				records[r.Target] = "unknown"
			} else {
				records[r.Target] = r.Action
			}
		}
		out.Attribute(records, tasks.SnapshotOwner)
	}
	if _, err = s.Observe(ctx, token, admin); err != nil {
		return zfs.Snapshots{}, err
	}
	if q != nil {
		result := "success"
		if !out.Available || len(out.Failed) > 0 {
			result = "failed"
		}
		err = s.record(ctx, db, e, result)
	} else if admin {
		_, err = s.snapshotAccess(token, nil, out.Skipped)
	}
	return out, err
}
