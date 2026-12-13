package auth

import (
	"qishu/internal/database/schema"
	"qishu/internal/modules/zfs"
	"strings"
	"testing"
)

func TestDeleteReceipt(t *testing.T) {
	a := schema.Account{ID: 42, PasswordHash: "server-only"}
	box := reviewCipher(a, "session")
	q := zfs.DeleteRequest{Name: "tank/a", Recursive: true}
	r := zfs.DeleteResult{PoolID: strings.Repeat("a", 64), Items: []zfs.DeleteItem{{Name: q.Name, ID: "2"}, {Name: "tank/a@s", ID: "3"}}}
	receipt, err := sealReview(box, q, r)
	if err != nil || strings.Contains(receipt, "tank") {
		t.Fatal("seal")
	}
	m := DatasetChange{Review: receipt}
	got, err := m.request(reviewCipher(a, "session"))
	if err != nil || got.Name != q.Name || !got.Recursive || got.Review["tank/a@s"] != "3" || len(got.Review) != 2 || got.Confirmed {
		t.Fatal("recovery")
	}
	if _, err = m.request(reviewCipher(a, "another")); err == nil {
		t.Fatal("wrong session")
	}
	a.ID++
	if _, err = m.request(reviewCipher(a, "session")); err == nil {
		t.Fatal("wrong account")
	}
	for _, bad := range []DatasetChange{{Review: receipt[:len(receipt)-3]}, {Review: receipt, Confirmed: true}, {Review: receipt, Name: q.Name}, {Review: receipt, Password: "secret"}} {
		if _, err := bad.request(box); err == nil {
			t.Fatal("invalid receipt")
		}
	}
	r.Items[1].Name = "tank/b"
	if _, err := sealReview(box, q, r); err == nil {
		t.Fatal("outside scope")
	}
}

func TestDeleteReviewRestoresUnknownWithoutHelper(t *testing.T) {
	s, _ := fixture(t)
	ctx := t.Context()
	token, err := s.Login(ctx, "test", "synthetic", "local")
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.account(ctx, schema.New(s.db), token)
	if err != nil {
		t.Fatal(err)
	}
	q := zfs.DeleteRequest{Name: "tank/a", Recursive: true}
	receipt, err := sealReview(reviewCipher(a, token), q, zfs.DeleteResult{PoolID: strings.Repeat("a", 64), Items: []zfs.DeleteItem{{Name: "tank/a@s", ID: "3"}, {Name: q.Name, ID: "2"}}})
	if err != nil {
		t.Fatal(err)
	}
	// 用相同数据库重建服务，前端只保留密文，未启动 Helper。
	restarted := New(s.db, s.policy)
	restarted.now = s.now
	m := DatasetChange{Review: receipt}
	r, err := restarted.DeleteDataset(ctx, token, "local", m)
	if err != nil || r.Code != "unavailable" || len(r.Items) != 2 || r.Items[0].Name != q.Name || r.Items[1].Name != "tank/a@s" || r.Items[0].State != "unknown" || r.Items[1].State != "unknown" || r.Version != "" || r.Receipt != "" {
		t.Fatal(r, err)
	}
	if err := s.Logout(ctx, token); err != nil {
		t.Fatal(err)
	}
	if r, err = restarted.DeleteDataset(ctx, token, "local", m); err != Unauthorized || len(r.Items) != 0 {
		t.Fatal("session revoked")
	}
}
