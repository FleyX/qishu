package auth

import (
	"context"
	"qishu/internal/modules/zfs"
	"testing"
	"time"
)

func TestSnapshotGrant(t *testing.T) {
	s, now := fixture(t)
	token := signedIn(t, s, "test")
	ctx := t.Context()
	calls := 0
	read := func(_ context.Context, p zfs.SnapshotPool, check func() error) (zfs.Snapshots, error) {
		if p.Pool == "" {
			return zfs.Snapshots{Available: true, Skipped: []zfs.SnapshotPool{{Pool: "tank", ID: "123"}}}, nil
		}
		if p.ID != "123" || check() != nil {
			t.Fatal("wrong target")
		}
		calls++
		return zfs.Snapshots{Available: true}, nil
	}
	issue := func() *SnapshotWake {
		out, e := s.Snapshots(ctx, token, nil, read)
		if e != nil || out.Skipped[0].Ticket == "" {
			t.Fatal(e)
		}
		return &SnapshotWake{"tank", out.Skipped[0].Ticket, true}
	}
	stale, q := issue(), issue()
	for _, bad := range []*SnapshotWake{stale, {"tank", q.Ticket, false}, {"other", q.Ticket, true}} {
		if _, err := s.Snapshots(ctx, token, bad, read); err != Invalid {
			t.Fatal(err)
		}
	}
	if _, err := s.Snapshots(ctx, token, q, read); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Snapshots(ctx, token, q, read); err != Invalid || calls != 1 {
		t.Fatal(err, calls)
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM audit_events WHERE action='readSnapshots' AND target='tank' AND result IN ('pending','success')").Scan(&n); err != nil || n != 2 {
		t.Fatal(err, n)
	}
	q = issue()
	*now = now.Add(2 * time.Minute)
	if _, err := s.Snapshots(ctx, token, q, read); err != Invalid || calls != 1 {
		t.Fatal(err)
	}
	if _, err := s.Snapshots(ctx, token, nil, func(context.Context, zfs.SnapshotPool, func() error) (zfs.Snapshots, error) {
		*now = now.Add(3 * time.Hour)
		return zfs.Snapshots{Available: true}, nil
	}); err != Unauthorized {
		t.Fatal(err)
	}
}
