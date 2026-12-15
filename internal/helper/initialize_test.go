package helper

import (
	"context"
	"qishu/internal/modules/disks"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestInitializationTicket(t *testing.T) {
	ctx := t.Context()
	q := disks.Initialization{Name: "sda", Target: strings.Repeat("a", 64), AllowWake: true}
	f := initializationFrame{strings.Repeat("c", 64), q}
	writes := 0
	run := func(ctx context.Context, q disks.Initialization) disks.InitReport {
		if q.Confirmed {
			if _, ok := ctx.Deadline(); !ok {
				t.Fatal("missing ticket deadline")
			}
			if q.Ticket != "baseline" {
				t.Fatal(q)
			}
			writes++
			return disks.InitReport{Code: "accepted"}
		}
		return disks.InitReport{Code: "preview", Ticket: "baseline"}
	}
	for _, change := range []func(*initializationFrame){
		func(d *initializationFrame) { d.Owner = "other" },
		func(d *initializationFrame) { d.Change.Target = strings.Repeat("d", 64) },
		func(d *initializationFrame) { d.Change.Name = "sdb" },
		func(d *initializationFrame) {},
	} {
		d := f
		d.Change.Ticket = f.apply(ctx, run).Ticket
		d.Change.Confirmed = true

		prior := d
		change(&d)
		d.apply(ctx, run)
		if prior.apply(ctx, run).Code != "changed" {
			t.Fatal("replay")
		}
	}
	if writes != 1 {
		t.Fatal(writes)
	}
}

func TestInitializationExpiresDuringReview(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := initializationFrame{Owner: strings.Repeat("c", 64), Change: disks.Initialization{Name: "sda", Target: strings.Repeat("a", 64), AllowWake: true}}
		ctx := context.Background()
		f.Change.Ticket = f.apply(ctx, func(context.Context, disks.Initialization) disks.InitReport {
			return disks.InitReport{Code: "preview", Ticket: "version"}
		}).Ticket
		f.Change.Confirmed = true
		time.Sleep(119 * time.Second)
		f.apply(ctx, func(ctx context.Context, _ disks.Initialization) disks.InitReport {
			time.Sleep(2 * time.Second)
			if ctx.Err() != context.DeadlineExceeded {
				t.Fatal("review extended the ticket")
			}
			return disks.InitReport{Code: "blocked"}
		})
	})
}
