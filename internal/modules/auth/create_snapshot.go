package auth

import (
	"context"
	"crypto/cipher"
	"encoding/base64"
	"encoding/json/v2"
	"time"

	"qishu/internal/database/schema"
	"qishu/internal/helper"
	"qishu/internal/modules/zfs"
)

type SnapshotChange struct {
	zfs.SnapshotSpec
	Receipt   string `json:"receipt"`
	Confirmed bool   `json:"confirmed"`
	Review    bool   `json:"review"`
	Wake      string `json:"wake"`
}
type SnapshotReport struct {
	Name    string               `json:"name"`
	Dataset string               `json:"dataset"`
	Code    string               `json:"code"`
	Receipt string               `json:"receipt,omitempty"`
	Wake    string               `json:"wake,omitempty"`
	Items   []zfs.SnapshotTarget `json:"items,omitempty"`
}
type snapshotAction struct {
	key   string
	until time.Time
}

// 刷新或新预览废止同一会话的写授权，保留密封清单供重启后只读核对。
func (s *Service) snapshotAction(token, key string, issue bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	session := digest(token)
	now := s.now()
	old := s.snapshotActions[session]
	delete(s.snapshotActions, session)
	if issue {
		if s.snapshotActions == nil {
			s.snapshotActions = map[string]snapshotAction{}
		}
		for k, v := range s.snapshotActions {
			if !now.Before(v.until) {
				delete(s.snapshotActions, k)
			}
		}
		s.snapshotActions[session] = snapshotAction{digest(key), now.Add(2 * time.Minute)}
		return true
	}
	return key == "" || old.key == digest(key) && now.Before(old.until)
}

func (m SnapshotChange) frame(box cipher.AEAD, token string) (zfs.SnapshotFrame, error) {
	f := zfs.SnapshotFrame{Owner: digest("snapshot:" + token), Confirmed: m.Confirmed, Review: m.Review, Wake: m.Wake}
	if m.Receipt != "" {
		if m.SnapshotSpec != (zfs.SnapshotSpec{}) || m.Review == m.Confirmed {
			return f, Invalid
		}
		b, e := base64.RawURLEncoding.Strict().DecodeString(m.Receipt)
		if e != nil {
			return f, Invalid
		}
		raw, e := box.Open(nil, nil, b, []byte("snapshot-v1"))
		if e != nil || json.Unmarshal(raw, &f.SnapshotPlan, json.RejectUnknownMembers(true)) != nil {
			return f, Invalid
		}
	} else {
		f.SnapshotSpec = m.SnapshotSpec
	}
	if !f.Valid() {
		return f, Invalid
	}
	return f, nil
}

func (s *Service) CreateSnapshot(ctx context.Context, token string, m SnapshotChange) (out SnapshotReport, err error) {
	e := event{"?", "previewSnapshot", "-"}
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
	box := reviewCipher(a, token)
	f, err := m.frame(box, token)
	if err != nil {
		return out, err
	}
	e.target = f.Dataset + "@" + f.Name
	key := m.Wake
	if f.Confirmed {
		e.action = "createSnapshot"
		key = m.Receipt
	} else if f.Review {
		e.action = "reviewSnapshot"
	}
	if f.Recursive {
		e.action += "Tree"
	}
	if !s.snapshotAction(token, key, false) {
		return SnapshotReport{Code: "expired"}, nil
	}
	if err = s.record(ctx, db, e, "pending"); err != nil {
		return out, err
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return out, err
	}
	s.mu.Lock()
	native := s.policy.Mode == "native"
	s.mu.Unlock()
	r := zfs.SnapshotResult{Code: "unavailable"}
	// 已确认的操作在浏览器断线后仍需收取 Helper 结果并记录归属。
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
	defer cancel()
	if native {
		call := ctx
		if f.Confirmed {
			call = work
		}
		r = helper.CreateSnapshot(call, f)
	}
	out = SnapshotReport{Name: f.Name, Dataset: f.Dataset, Code: r.Code, Items: r.Items, Wake: r.Wake}
	if r.Code == "preview" {
		b, e := json.Marshal(r.SnapshotPlan)
		if e != nil {
			return out, e
		}
		out.Receipt = base64.RawURLEncoding.EncodeToString(box.Seal(nil, nil, b, []byte("snapshot-v1")))
		s.snapshotAction(token, out.Receipt, true)
	} else if r.Code == "wake" {
		s.snapshotAction(token, r.Wake, true)
	}
	if (f.Review || f.Confirmed) && len(out.Items) == 0 && r.Code != "wake" {
		out.Items = f.Items
		for i := range out.Items {
			out.Items[i].State = "unknown"
		}
	}
	if f.Review || f.Confirmed {
		s.snapshotEvidence(work, db, e.actor, f, &out)
		if f.Review && r.Code == "unknown" && len(r.Items) > 0 {
			out.Code = "reviewed"
		}
	}
	result := "failed"
	switch out.Code {
	case "wake":
		result = "snapshotWakeRequired"
	case "ok", "preview", "reviewed":
		result = "success"
	case "unknown":
		result = "unknown"
	}
	if err = s.record(work, db, e, result); err != nil {
		return SnapshotReport{}, err
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return SnapshotReport{}, err
	}
	return out, nil
}

func (s *Service) snapshotEvidence(ctx context.Context, db *schema.Queries, actor string, f zfs.SnapshotFrame, out *SnapshotReport) {
	defer func() {
		for i := range out.Items {
			out.Items[i].Evidence = ""
		}
	}()
	if f.Review {
		rows, err := db.SnapshotReviewEvidence(ctx)
		if err != nil {
			out.Code = "unknown"
			return
		}
		seen := make(map[schema.SnapshotReviewEvidenceRow]bool)
		for _, row := range rows {
			seen[row] = true
		}
		for i, item := range out.Items {
			if item.Evidence == "" {
				continue
			}
			proof := digest("snapshot-proof:" + f.Version + ":" + item.Evidence)
			if seen[schema.SnapshotReviewEvidenceRow{Action: "snapshotVerified", Target: proof}] && seen[schema.SnapshotReviewEvidenceRow{Action: "snapshotCreated", Target: item.Evidence}] && !seen[schema.SnapshotReviewEvidenceRow{Action: "externalSnapshotCreated", Target: item.Evidence}] {
				out.Items[i].State = "created"
			}
		}
		return
	}
	if out.Code != "ok" && out.Code != "unknown" {
		return
	}
	// 归属和操作证明一起落库，避免中途失败只留下部分证据。
	tx, err := s.db.BeginTx(ctx, nil)
	if err == nil {
		defer tx.Rollback()
		q := schema.New(tx)
		for _, item := range out.Items {
			if item.State != "created" {
				continue
			}
			proof := digest("snapshot-proof:" + f.Version + ":" + item.Evidence)
			if err = s.record(ctx, q, event{actor, "snapshotCreated", item.Evidence}, "success"); err != nil {
				break
			}
			if err = s.record(ctx, q, event{actor, "snapshotVerified", proof}, "success"); err != nil {
				break
			}
		}
		if err == nil {
			err = tx.Commit()
		}
	}
	if err != nil {
		out.Code = "unknown"
		for i, item := range out.Items {
			if item.State == "created" {
				out.Items[i].State = "unknown"
			}
		}
	}
}
