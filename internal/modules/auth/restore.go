package auth

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"qishu/internal/database/schema"
	"qishu/internal/helper"
	"qishu/internal/modules/zfs"
	"time"
)

type RestoreChange struct {
	zfs.RestoreSpec
	ConfirmName string `json:"confirmName"`
	Password    string `json:"password"`
	Confirmed   bool   `json:"confirmed"`
	Review      bool   `json:"review"`
	Receipt     string `json:"receipt"`
	Wake        string `json:"wake"`
	Cancel      bool   `json:"cancel"`
}
type RestoreReport struct {
	zfs.RestoreSpec
	Code    string              `json:"code"`
	Items   []zfs.RestoreImpact `json:"items,omitempty"`
	Written string              `json:"written,omitempty"`
	Receipt string              `json:"receipt,omitempty"`
	Wake    string              `json:"wake,omitempty"`
}

func (s *Service) Restore(ctx context.Context, token, source string, m RestoreChange) (out RestoreReport, err error) {
	e := event{"?", "previewRestore", "-"}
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
	if m == (RestoreChange{Cancel: true}) {
		s.snapshotAction(token, "", false)
		return RestoreReport{Code: "cancelled"}, nil
	}
	box := reviewCipher(a, token)
	aad := []byte("restore-v1")
	f := zfs.RestoreFrame{Owner: digest("restore:" + token), Confirmed: m.Confirmed, Review: m.Review, ConfirmName: m.ConfirmName, Wake: m.Wake}
	f.RestoreSpec = m.RestoreSpec
	if m.Cancel {
		return out, Invalid
	}
	if m.Receipt != "" {
		if m.RestoreSpec != (zfs.RestoreSpec{}) || m.Review == m.Confirmed {
			return out, Invalid
		}
		b, err := base64.RawURLEncoding.Strict().DecodeString(m.Receipt)
		if err != nil {
			return out, Invalid
		}
		raw, err := box.Open(nil, nil, b, aad)
		if err != nil || json.Unmarshal(raw, &f.RestorePlan, json.RejectUnknownMembers(true)) != nil {
			return out, Invalid
		}
	}
	if !f.Valid() {
		return out, Invalid
	}
	e.target = f.Source
	if f.Target != "" {
		e.target += " -> " + f.Target
	}
	key := m.Wake
	if f.Confirmed {
		e.action = f.Action + "Snapshot"
		key = m.Receipt
	} else if f.Review {
		e.action = "reviewRestore"
	}
	if !s.snapshotAction(token, key, false) {
		return RestoreReport{Code: "expired"}, nil
	}
	if f.Confirmed && f.Action == "rollback" {
		if m.Password == "" {
			return out, Confirmation
		}
		checked, err := s.verify(ctx, a.Username, m.Password, source)
		if err != nil {
			return out, err
		}
		if checked != a {
			return out, Unauthorized
		}
	} else if m.Password != "" {
		return out, Invalid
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
	r := zfs.RestoreResult{Code: "unavailable"}
	work, cancel := context.WithTimeout(context.WithoutCancel(ctx), 45*time.Second)
	defer cancel()
	if native {
		call := ctx
		if f.Confirmed {
			call = work
		}
		r = helper.Restore(call, f)
	}
	out = RestoreReport{RestoreSpec: f.RestoreSpec, Code: r.Code, Items: r.Items, Written: r.Written, Wake: r.Wake}
	if r.Code == "preview" {
		b, err := json.Marshal(r.RestorePlan)
		if err != nil {
			return out, err
		}
		out.Receipt = base64.RawURLEncoding.EncodeToString(box.Seal(nil, nil, b, aad))
		s.snapshotAction(token, out.Receipt, true)
	} else if r.Code == "wake" {
		s.snapshotAction(token, r.Wake, true)
	}
	result := "failed"
	switch r.Code {
	case "preview", "ok", "matched":
		result = "success"
	case "unknown":
		result = "unknown"
	case "wake":
		result = "snapshotWakeRequired"
	}
	if err = s.record(work, db, e, result); err != nil {
		return RestoreReport{}, err
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return RestoreReport{}, err
	}
	return out, nil
}
