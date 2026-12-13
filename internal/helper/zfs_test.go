package helper

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"qishu/internal/modules/zfs"
)

func TestPoolEventsDeadlineReleasesHelper(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slot := make(chan struct{}, 1)
		blocked := make(chan struct{})
		ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
		defer cancel()
		calls := 0
		work := func() zfs.Evidence { calls++; <-blocked; return zfs.Evidence{State: "ok"} }
		if r := runPoolEvents(ctx, slot, work); r.State != "failed" {
			t.Fatal(r)
		}
		for range 10 {
			if r := runPoolEvents(t.Context(), slot, work); r.State != "unavailable" {
				t.Fatal(r)
			}
		}
		close(blocked)
		synctest.Wait()
		if r := runPoolEvents(ctx, slot, work); r.State != "failed" || calls != 1 {
			t.Fatal(r, calls)
		}
		if r := runPoolEvents(t.Context(), slot, work); r.State != "ok" || calls != 2 {
			t.Fatal(r, calls)
		}
	})
}
