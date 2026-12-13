package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"strings"

	"qishu/internal/database/schema"
	"qishu/internal/helper"
	"qishu/internal/modules/tasks"
	"qishu/internal/modules/zfs"
)

type ReplacementRequest struct {
	Change      zfs.Replacement `json:"change"`
	Password    string          `json:"password"`
	ConfirmName string          `json:"confirmName"`
	Status      bool            `json:"status"`
}

func (s *Service) Replace(ctx context.Context, token, source string, m ReplacementRequest) (out zfs.ReplacementReport, err error) {
	e := event{"?", "replacementRequest", "-"}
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
	if m.Status {
		if !tasks.ValidPool(q.Pool) || q != (zfs.Replacement{Pool: q.Pool}) || m.Password != "" || m.ConfirmName != "" {
			return out, Invalid
		}
	} else {
		if !q.Valid() {
			return out, Invalid
		}
		e.action = "previewReplacement"
		e.target = q.Pool + " " + q.Position + " " + q.Target
		if q.Confirmed {
			e.action = "replaceDisk"
			e.target = strings.Join([]string{q.Pool, q.Position, q.Target, q.PoolID, q.Member}, " ")
			if m.ConfirmName != q.Pool+"/"+q.Position+"/"+q.Member || m.Password == "" {
				return out, Confirmation
			}
			checked, err := s.verify(ctx, a.Username, m.Password, source)
			if err != nil {
				return out, err
			}
			if checked != a {
				return out, Unauthorized
			}
			e.target += " " + rand.Text()
		} else if m.Password != "" || m.ConfirmName != "" {
			return out, Invalid
		}
	}
	s.mu.Lock()
	native := s.policy.Mode == "native"
	s.mu.Unlock()
	if !native {
		return zfs.ReplacementReport{Code: "unavailable"}, nil
	}
	if !m.Status {
		if err = s.record(ctx, db, e, "pending"); err != nil {
			return out, err
		}
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return out, err
	}
	if m.Status {
		// 同池拒绝的后续尝试不能遮住已提交的重建。随机编号区分同一目标的多次请求。
		row, err := db.LatestReplacement(ctx, q.Pool+" ")
		if err == sql.ErrNoRows {
			return zfs.ReplacementReport{Code: "none"}, nil
		}
		if err != nil {
			return out, err
		}
		parts := strings.Fields(row.Target)
		if len(parts) != 6 {
			return zfs.ReplacementReport{Code: "unknown"}, nil
		}
		q.Position, q.Target, q.PoolID, q.Member = parts[1], parts[2], parts[3], parts[4]
		proof, err := db.ReplacementEvidence(ctx, row.Target)
		if err != nil && err != sql.ErrNoRows {
			return out, err
		}
		out = zfs.ReplacementStatus(ctx, q, proof)
	} else {
		out = helper.Replace(ctx, q, digest("replacement:"+token))
		if q.Confirmed && out.Proof != "" {
			if s.record(context.WithoutCancel(ctx), db, event{e.actor, "replacementEvidence", e.target}, out.Proof) != nil {
				out.Code = "unknown"
			}
		}
		out.Proof = ""
		if s.record(context.WithoutCancel(ctx), db, e, out.Code) != nil {
			out.Code = "unknown"
		}
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return zfs.ReplacementReport{}, err
	}
	return out, nil
}
