package auth

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"qishu/internal/database/schema"
	"qishu/internal/helper"
	"qishu/internal/modules/zfs"
)

type DatasetChange struct {
	Name        string `json:"name"`
	Recursive   bool   `json:"recursive"`
	Version     string `json:"version"`
	Confirmed   bool   `json:"confirmed"`
	ConfirmName string `json:"confirmName"`
	Password    string `json:"password"`
	Review      string `json:"review"`
}
type DatasetReport struct {
	zfs.DeleteResult
	Receipt string `json:"receipt,omitempty"`
}

// 只有 Web 持有账户验证串。分离用途并绑定当前会话，重启后原会话仍能核对，换用户或改密后不可解封。
func reviewCipher(a schema.Account, token string) cipher.AEAD {
	key := hmac.New(sha256.New, []byte(a.PasswordHash))
	fmt.Fprintf(key, "zfs-delete-review-v1:%d:%s", a.ID, token)
	block, _ := aes.NewCipher(key.Sum(nil))
	box, _ := cipher.NewGCMWithRandomNonce(block)
	return box
}
func sealReview(box cipher.AEAD, q zfs.DeleteRequest, out zfs.DeleteResult) (string, error) {
	review := zfs.DeleteRequest{Name: q.Name, Recursive: q.Recursive, PoolID: out.PoolID, Review: map[string]string{}}
	for _, item := range out.Items {
		review.Review[item.Name] = item.ID
	}
	if !review.Valid() || len(review.Review) != len(out.Items) {
		return "", Invalid
	}
	b, err := json.Marshal(review)
	if err != nil || len(b) > zfs.DeleteManifestLimit {
		return "", Invalid
	}
	return base64.RawURLEncoding.EncodeToString(box.Seal(nil, nil, b, nil)), nil
}
func (m DatasetChange) request(box cipher.AEAD) (zfs.DeleteRequest, error) {
	if m.Review == "" {
		return zfs.DeleteRequest{Name: m.Name, Recursive: m.Recursive, Version: m.Version, Confirmed: m.Confirmed, ConfirmName: m.ConfirmName}, nil
	}
	var q zfs.DeleteRequest
	if m != (DatasetChange{Review: m.Review}) {
		return q, Invalid
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(m.Review)
	if err != nil {
		return q, Invalid
	}
	raw, err := box.Open(nil, nil, b, nil)
	if err != nil || json.Unmarshal(raw, &q, json.RejectUnknownMembers(true)) != nil || q.Review == nil || !q.Valid() {
		return zfs.DeleteRequest{}, Invalid
	}
	return q, nil
}
func (s *Service) DeleteDataset(ctx context.Context, token, source string, m DatasetChange) (out DatasetReport, err error) {
	e := event{"?", "deleteDataset", "-"}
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
	q, err := m.request(box)
	if err != nil {
		return out, err
	}
	if !q.Valid() {
		return out, Invalid
	}
	if q.Recursive {
		e.action = "deleteDatasetTree"
	}
	e.target = q.Name
	if q.Confirmed {
		if m.Password == "" {
			return out, Confirmation
		}
		checked, e := s.verify(ctx, a.Username, m.Password, source)
		if e != nil {
			return out, e
		}
		if checked != a {
			return out, Unauthorized
		}
	} else if m.Password != "" {
		return out, Invalid
	}
	s.mu.Lock()
	native := s.policy.Mode == "native"
	s.mu.Unlock()
	if !native && q.Review == nil {
		out.Code = "unavailable"
		return out, nil
	}
	if q.Confirmed {
		if err = s.record(ctx, db, e, "pending"); err != nil {
			return out, err
		}
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return out, err
	}
	out.Code = "unavailable"
	if native {
		out.DeleteResult = helper.DeleteDataset(ctx, zfs.DeleteFrame{DeleteRequest: q, Owner: digest("zfs-delete:" + token)})
	}
	// 只能使用当前账户和会话解封的清单。断线后即使 Helper 没有响应，也不能丢失待核对对象。
	if q.Review != nil && len(out.Items) != len(q.Review) {
		if out.Code != "unavailable" {
			out.Code = "unknown"
		}
		out.Items = q.ReviewItems()
	}
	if out.Code == "preview" {
		out.Receipt, err = sealReview(box, q, out.DeleteResult)
		if err != nil {
			return DatasetReport{}, err
		}
	}
	out.PoolID = ""
	if q.Confirmed {
		result := "failed"
		if out.Code == "ok" {
			result = "success"
		} else if out.Code == "unknown" || out.Code == "incomplete" {
			result = "unknown"
		}
		if s.record(context.WithoutCancel(ctx), db, e, result) != nil {
			out.Code = "unknown"
		}
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return DatasetReport{}, err
	}
	return out, nil
}
