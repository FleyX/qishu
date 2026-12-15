package helper

import (
	"context"
	"qishu/internal/modules/zfs"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestTransferTicket(t *testing.T) {
	for _, mode := range []string{"normal", "destroy", "upgrade"} {
		t.Run(mode, func(t *testing.T) { testTransferTicket(t, mode) })
	}
}
func testTransferTicket(t *testing.T, mode string) {
	ctx := t.Context()
	q := zfs.Transfer{Name: "demo", ID: "1", Mode: mode, AllowWake: true}
	f := transferFrame{strings.Repeat("c", 64), q}
	writes := 0
	run := func(ctx context.Context, q zfs.Transfer) zfs.TransferReport {
		if q.Confirmed {
			if _, ok := ctx.Deadline(); !ok {
				t.Fatal("missing ticket deadline")
			}
			if q.Ticket != "baseline" {
				t.Fatal(q)
			}
			writes++
			return zfs.TransferReport{Code: "accepted"}
		}
		return zfs.TransferReport{Code: "preview", Ticket: "baseline"}
	}
	for _, change := range []func(*transferFrame){
		func(d *transferFrame) { d.Owner = "other" },
		func(d *transferFrame) { d.Change.Mode = "temporary" },
		func(d *transferFrame) {
			if mode == "destroy" {
				d.Change.Mode = "upgrade"
			} else {
				d.Change.Mode = "destroy"
			}
		},
		func(d *transferFrame) { d.Change.Name = "sdb" },
		func(d *transferFrame) { d.Change.ID = "2" },
		func(d *transferFrame) {},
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

func TestTransferExpiresDuringReview(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := transferFrame{Owner: strings.Repeat("c", 64), Change: zfs.Transfer{Name: "demo", ID: "1", Mode: "normal", AllowWake: true}}
		ctx := context.Background()
		f.Change.Ticket = f.apply(ctx, func(context.Context, zfs.Transfer) zfs.TransferReport {
			return zfs.TransferReport{Code: "preview", Ticket: "version"}
		}).Ticket
		f.Change.Confirmed = true
		time.Sleep(119 * time.Second)
		f.apply(ctx, func(ctx context.Context, _ zfs.Transfer) zfs.TransferReport {
			time.Sleep(2 * time.Second)
			if ctx.Err() != context.DeadlineExceeded {
				t.Fatal("review extended the ticket")
			}
			return zfs.TransferReport{Code: "blocked"}
		})
	})
}

func TestTransferRequiresChallenge(t *testing.T) {
	for _, mode := range []string{"normal", "temporary", "readonly", "export", "destroy", "upgrade"} {
		f := taskFrame{Transfer: &transferFrame{Change: zfs.Transfer{Mode: mode}}}
		if f.needsPoolApproval() {
			t.Fatal("preview", mode)
		}
		f.Transfer.Change.Confirmed = true
		if !f.needsPoolApproval() {
			t.Fatal("legacy frame", mode)
		}
	}
}
