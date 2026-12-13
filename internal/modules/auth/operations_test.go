package auth

import (
	"context"
	"testing"
	"time"

	"qishu/internal/modules/environment"
)

func TestCancelAndPublish(t *testing.T) {
	for _, cancelFirst := range []bool{true, false} {
		s, _ := fixture(t)
		token := signedIn(t, s, "test")
		ctx := t.Context()
		submitted, disconnect := context.WithCancel(ctx)
		started, release, returned := make(chan struct{}), make(chan struct{}), make(chan struct{})
		id, err := s.Submit(submitted, token, func(work context.Context, _ bool, h *environment.Rescan) (environment.Snapshot, error) {
			if err := h.Collected(); err != nil {
				t.Error(err)
			}
			close(started)
			<-release
			err := h.Publish(environment.Snapshot{})
			if cancelFirst && work.Err() == nil {
				t.Error("cancel signal missing")
			}
			close(returned)
			return environment.Snapshot{}, err
		})
		if err != nil {
			t.Fatal(err)
		}
		disconnect()
		<-started
		check := func(status string, progress int64) {
			t.Helper()
			rows, err := s.Operations(ctx, token, "")
			if err != nil || len(rows) != 1 || rows[0].ID != id || rows[0].Status != status || rows[0].Progress != progress {
				t.Fatal(rows, err)
			}
		}
		check("running", 50)
		if _, err = s.Submit(ctx, token, nil); err != ScanBusy {
			t.Fatal(err)
		}
		if cancelFirst {
			if err = s.CancelScan(ctx, token, id); err != nil {
				t.Fatal(err)
			}
			check("cancelling", 50)
		}
		close(release)
		<-returned
		if err = s.CancelScan(ctx, token, id); err != CannotCancel {
			t.Fatal(err)
		}
		s.StopScans()
		if cancelFirst {
			check("cancelled", 50)
		} else {
			check("done", 100)
		}
	}
}

func TestRecoveryAndPassiveReads(t *testing.T) {
	s, now := fixture(t)
	ctx := t.Context()
	token := signedIn(t, s, "test")
	_, err := s.db.ExecContext(ctx, `INSERT INTO operations VALUES
 ('a','scan','running',50,'pending',1),
 ('b','scan','cancelling',100,'published',2),
 ('c','scan','done',100,'published',3)`)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.RecoverScans(ctx); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(119 * time.Minute)
	if _, err = s.Observe(ctx, token, true); err != nil {
		t.Fatal(err)
	}
	rows, err := s.Operations(ctx, token, "")
	if err != nil || len(rows) != 3 || rows[0].Status != "done" || rows[1].Status != "unknown" || rows[2].Status != "interrupted" {
		t.Fatal(rows, err)
	}
	*now = now.Add(time.Minute)
	if _, err = s.Observe(ctx, token, true); err != Unauthorized {
		t.Fatal("idle extended", err)
	}
}
