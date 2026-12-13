package helper

import (
	"context"
	"qishu/internal/modules/zfs"
	"strings"
	"testing"
)

func TestReplacementTicket(t *testing.T) {
	ctx := t.Context()
	q := zfs.Replacement{Pool: "tank", Position: "data.0.0", Target: strings.Repeat("a", 64), Revision: strings.Repeat("b", 64), AllowWake: true}
	f := replacementFrame{strings.Repeat("c", 64), q}
	writes := 0
	run := func(_ context.Context, q zfs.Replacement) zfs.ReplacementReport {
		if q.Confirmed {
			if q.Ticket != "baseline" {
				t.Fatal(q)
			}
			writes++
			return zfs.ReplacementReport{Code: "accepted"}
		}
		return zfs.ReplacementReport{Code: "preview", Ticket: "baseline", PoolID: "1", Member: "2"}
	}
	for _, change := range []func(*replacementFrame){
		func(d *replacementFrame) { d.Owner = "other" },
		func(d *replacementFrame) { d.Change.Target = strings.Repeat("d", 64) },
		func(d *replacementFrame) { d.Change.Member = "3" },
		func(d *replacementFrame) {},
	} {
		d := f
		d.Change.Ticket = f.apply(ctx, run).Ticket
		d.Change.Confirmed = true
		d.Change.PoolID = "1"
		d.Change.Member = "2"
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
