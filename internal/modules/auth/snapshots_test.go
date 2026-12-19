package auth

import (
	"context"
	"qishu/internal/modules/zfs"
	"testing"
	"time"
)

func TestSnapshotSessionExpiry(t *testing.T) {
	s, now := fixture(t)
	token := signedIn(t, s, "test")
	ctx := t.Context()
	if _, err := s.Snapshots(ctx, token, func(context.Context) (zfs.Snapshots, error) {
		*now = now.Add(3 * time.Hour)
		return zfs.Snapshots{Available: true}, nil
	}); err != Unauthorized {
		t.Fatal(err)
	}
}
