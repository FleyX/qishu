package helper

import (
	"context"
	"qishu/internal/modules/zfs"
	"testing"
)

func TestKeyTicket(t *testing.T) {
	for _, change := range []string{"owner", "mode", "name", "none"} {
		f := keyChangeFrame{Owner: "session", Change: zfs.KeyChange{Mode: "load", Name: "tank/vault", AllowWake: true}}
		calls := 0
		run := func(ctx context.Context, q zfs.KeyChange) zfs.KeyReport {
			if !q.Confirmed {
				return zfs.KeyReport{Code: "preview", Ticket: "revision"}
			}
			calls++
			if q.Ticket != "revision" {
				t.Fatal("revision")
			}
			return zfs.KeyReport{Code: "unknown"}
		}
		f.Change.Ticket = f.apply(t.Context(), run).Ticket
		f.Change.Confirmed = true
		f.Passphrase = "synthetic"
		if !(taskFrame{KeyChange: &f}).needsPoolApproval() {
			t.Fatal("approval")
		}
		orig := f
		switch change {
		case "owner":
			f.Owner = "other"
		case "mode":
			f.Change.Mode = "change"
		case "name":
			f.Change.Name = "tank/other"
		}
		f.apply(t.Context(), run)
		if orig.apply(t.Context(), run).Code != "changed" || calls > 1 || (calls == 1) != (change == "none") {
			t.Fatal(change, calls)
		}
	}
}
