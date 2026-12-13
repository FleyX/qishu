package auth

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"strings"
	"testing"
	"time"

	"qishu/internal/database/schema"
	"qishu/internal/modules/zfs"
)

func TestSnapshotRecovery(t *testing.T) {
	s, now := fixture(t)
	ctx := t.Context()
	token := signedIn(t, s, "test")
	db := schema.New(s.db)
	a, err := s.account(ctx, db, token)
	if err != nil {
		t.Fatal(err)
	}
	plan := zfs.SnapshotPlan{SnapshotSpec: zfs.SnapshotSpec{Dataset: "tank", Name: "manual"}, Version: strings.Repeat("b", 64), PoolID: "8", Items: []zfs.SnapshotTarget{{Dataset: "tank", Kind: "filesystem", ID: "1", State: "pending"}}}
	b, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	receipt := base64.RawURLEncoding.EncodeToString(reviewCipher(a, token).Seal(nil, nil, b, []byte("snapshot-v1")))
	m := SnapshotChange{Receipt: receipt, Review: true}
	if _, err = m.frame(reviewCipher(a, "another"), "another"); err == nil {
		t.Fatal("cross session")
	}
	restarted := New(s.db, s.policy)
	restarted.now = s.now
	out, err := restarted.CreateSnapshot(ctx, token, m)
	if err != nil || len(out.Items) != 1 || out.Items[0].State != "unknown" {
		t.Fatal(out, err)
	}
	confirm := SnapshotChange{Receipt: receipt, Confirmed: true}
	out, err = restarted.CreateSnapshot(ctx, token, confirm)
	if err != nil || out.Code != "expired" {
		t.Fatal(out, err)
	}
	s.snapshotAction(token, receipt, true)
	if _, err = s.Snapshots(ctx, token, nil, func(context.Context, zfs.SnapshotPool, func() error) (zfs.Snapshots, error) {
		return zfs.Snapshots{}, context.DeadlineExceeded
	}); err != context.DeadlineExceeded {
		t.Fatal(err)
	}
	if s.snapshotAction(token, receipt, false) {
		t.Fatal("refresh")
	}
	s.snapshotAction(token, receipt, true)
	*now = now.Add(2 * time.Minute)
	if s.snapshotAction(token, receipt, false) {
		t.Fatal("expired")
	}
	s.snapshotAction(token, receipt, true)
	if !s.snapshotAction(token, receipt, false) || s.snapshotAction(token, receipt, false) {
		t.Fatal("replay")
	}
	f := zfs.SnapshotFrame{SnapshotPlan: plan, Confirmed: true}
	const id = "8:1:99:12"
	out = SnapshotReport{Code: "ok", Items: []zfs.SnapshotTarget{{State: "created", Evidence: id}}}
	s.snapshotEvidence(ctx, db, a.Username, f, &out)
	rows, err := db.SnapshotEvidence(ctx)
	if err != nil || len(rows) != 1 || rows[0].Target != id || rows[0].Action != "snapshotCreated" || out.Items[0].Evidence != "" {
		t.Fatal(rows, err)
	}
	f.Confirmed = false
	f.Review = true
	check := func(id, state string) {
		out.Items[0] = zfs.SnapshotTarget{State: "unknown", Evidence: id}
		s.snapshotEvidence(ctx, db, a.Username, f, &out)
		if out.Items[0].State != state {
			t.Fatal(out)
		}
	}
	check(id, "created")
	check("8:1:100:13", "unknown")
	if s.record(ctx, db, event{a.Username, "externalSnapshotCreated", id}, "success") != nil {
		t.Fatal("record")
	}
	check(id, "unknown")
	var count int
	if err = s.db.QueryRow("SELECT count(*) FROM audit_events WHERE target IN (?,?,?)", receipt, plan.Version, token).Scan(&count); err != nil || count != 0 {
		t.Fatal("audit leak")
	}
}
