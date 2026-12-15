package auth

import (
	"context"
	"crypto/rand"
	"time"

	"qishu/internal/database/schema"
	"qishu/internal/helper"
	"qishu/internal/modules/zfs"
)

type PoolCreationRequest struct {
	Change      zfs.PoolCreation `json:"change"`
	Password    string           `json:"password"`
	ConfirmName string           `json:"confirmName"`
}

func (s *Service) CreatePool(ctx context.Context, token, source string, m PoolCreationRequest) (out zfs.CreationReport, err error) {
	e := event{"?", "poolCreationRequest", "-"}
	defer s.failed(ctx, &e, &err)
	db := schema.New(s.db)
	a, err := s.account(ctx, db, token)
	if err != nil {
		return out, err
	}
	e.actor = a.Username
	if a.Role != "admin" {
		return out, Forbidden
	}
	q := m.Change

	if !q.Valid() {
		return out, Invalid
	}
	e.action = "previewPoolCreation"
	e.target = q.Intent()
	if q.Confirmed {
		e.action = "createPool"
	}
	if q.Mode != "" {
		e.action = "previewExpansion"
		if q.Confirmed {
			e.action = "expandPool"
		} else if q.Mode == "check" || q.Mode == "inspect" {
			e.action = "inspectExpansion"
		}
	}
	if q.Confirmed {
		if m.ConfirmName != q.Name || m.Password == "" {
			return out, Confirmation
		}
		checked, err := s.verify(ctx, a.Username, m.Password, source)
		if err != nil {
			return out, err
		}
		if checked != a {
			return out, Unauthorized
		}
	} else if m.Password != "" || m.ConfirmName != "" {
		return out, Invalid
	}
	e.target += " " + rand.Text()
	s.mu.Lock()
	native := s.policy.Mode == "native"
	s.mu.Unlock()
	if !native {
		return zfs.CreationReport{Code: "unavailable"}, nil
	}
	if err = s.record(ctx, db, e, "pending"); err != nil {
		return out, err
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return out, err
	}
	approve := s.poolApproval(token, a.ID)
	if q.Mode == "check" {
		evidence, err := db.ExpansionEvidence(ctx, q.Name+" "+q.PoolID)
		if err != nil || evidence != q.Check {
			return out, Invalid
		}
	}
	if q.Mode != "" && q.Confirmed {
		// 原连接挑战只会在 Helper 复核预期摘要后到达。先留存核对依据，最后查询会话期限。
		approve = func(ctx context.Context) time.Time {
			if s.record(ctx, db, event{a.Username, "expansionEvidence", q.Name + " " + q.PoolID}, q.Check) != nil {
				return time.Time{}
			}
			return s.poolApproval(token, a.ID)(ctx)
		}
	}
	out = helper.CreatePool(ctx, q, digest("poolCreation:"+token), approve)
	if q.Mode == "inspect" && out.Code == "inspected" {
		out.Check, _ = db.ExpansionEvidence(ctx, q.Name+" "+out.PoolID)
	}
	if s.record(context.WithoutCancel(ctx), db, e, out.Code) != nil {
		return zfs.CreationReport{Code: "unknown"}, nil
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return zfs.CreationReport{}, err
	}
	return out, nil
}

// 不续期，数据库排队时间也计入原会话的空闲和绝对期限。
func (s *Service) poolApproval(token string, id int64) func(context.Context) time.Time {
	return func(ctx context.Context) time.Time {
		ns, err := schema.New(s.db).PoolCreationExpiry(ctx, schema.PoolCreationExpiryParams{Digest: digest(token), ID: id})
		until := time.Unix(0, ns)
		if err != nil || ctx.Err() != nil || !s.now().Before(until) {
			return time.Time{}
		}
		return until
	}
}
