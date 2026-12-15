package helper

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"qishu/internal/modules/zfs"
	"testing"
	"time"
)

func TestPoolGrant(t *testing.T) {
	writes := 0
	run := func(ctx context.Context, q zfs.PoolCreation) zfs.CreationReport {
		if q.Confirmed {
			if _, ok := ctx.Deadline(); !ok || q.Ticket != "proof" {
				t.Fatal(q)
			}
			writes++
			return zfs.CreationReport{Code: "complete"}
		}
		return zfs.CreationReport{Code: "preview", Ticket: "proof"}
	}
	for i := 0; i < 3; i++ {
		f := poolCreationFrame{Owner: "session", Change: zfs.PoolCreation{Name: "tank", Groups: []zfs.PoolGroup{{Kind: "single"}}}}
		f.Change.Ticket = f.apply(t.Context(), run).Ticket
		f.Change.Confirmed = true
		other := f
		if i == 0 {
			other.Owner = "another"
		}
		if i == 1 {
			other.Change.Groups = []zfs.PoolGroup{{Kind: "mirror"}}
		}
		other.apply(t.Context(), run)
		if f.apply(t.Context(), run).Code != "changed" {
			t.Fatal("replay")
		}
	}
	if writes != 1 {
		t.Fatal(writes)
	}
}

func TestPoolConfirmationDuringInspection(t *testing.T) {
	for _, scenario := range []string{"active", "revoked", "disconnect", "disconnectAfterApproval", "expired"} {
		t.Run(scenario, func(t *testing.T) {
			addr := &net.UnixAddr{Name: t.TempDir() + "/pool", Net: "unix"}
			l, err := net.ListenUnix("unix", addr)
			if err != nil {
				t.Fatal(err)
			}
			defer l.Close()
			client, err := net.DialUnix("unix", nil, addr)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			server, err := l.AcceptUnix()
			if err != nil {
				t.Fatal(err)
			}
			defer server.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			deadline, _ := ctx.Deadline()
			client.SetDeadline(deadline)
			server.SetDeadline(deadline)
			if _, err := client.Write(poolConfirmation([]byte("{}"))); err != nil {
				t.Fatal(err)
			}
			kind, body, err := readFrame(server)
			if err != nil || kind != "poolConfirm" || string(body) != "{}" {
				t.Fatal(kind, err)
			}
			f := poolCreationFrame{Owner: "test"}
			ready, resume := make(chan struct{}), make(chan struct{})
			writes := 0
			run := func(ctx context.Context, q zfs.PoolCreation) zfs.CreationReport {
				if !q.Confirmed {
					return zfs.CreationReport{Code: "preview", Ticket: "proof"}
				}
				close(ready)
				select {
				case <-resume:
				case <-ctx.Done():
					return zfs.CreationReport{Code: "blocked"}
				}
				valid := poolApproval(server)(ctx)
				if valid != nil && valid() {
					writes++
					return zfs.CreationReport{Code: "complete"}
				}
				return zfs.CreationReport{Code: "blocked"}
			}
			f.Change.Ticket = f.apply(ctx, run).Ticket
			f.Change.Confirmed = true
			done := make(chan string, 1)
			go func() { done <- f.apply(ctx, run).Code }()
			<-ready
			if scenario == "disconnect" {
				client.Close()
			}
			close(resume)
			switch scenario {
			case "expired", "disconnectAfterApproval":
				var request [33]byte
				if _, err := io.ReadFull(client, request[:]); err != nil {
					t.Fatal(err)
				}
				expiry := time.Now().Add(-time.Second)
				if scenario == "disconnectAfterApproval" {
					expiry = deadline
				}
				if _, err := client.Write(binary.BigEndian.AppendUint64(request[1:], uint64(expiry.UnixNano()))); err != nil {
					t.Fatal(err)
				}
				if scenario == "expired" {
					client.CloseWrite()
				} else {
					client.Close()
				}
			case "active", "revoked":
				if answerPoolChallenge(ctx, client, func(context.Context) time.Time {
					if scenario == "revoked" {
						return time.Time{}
					}
					return deadline
				}) == nil {
					t.Fatal("challenge")
				}
			}
			code := <-done
			if (scenario == "active") != (code == "complete") || (writes == 1) != (scenario == "active") {
				t.Fatal(code, writes)
			}
			if f.apply(ctx, run).Code != "changed" {
				t.Fatal("replay")
			}
		})
	}
}

func TestExpansionTicketScope(t *testing.T) {
	for _, field := range []string{"check", "mode", "pool", "group", "disk", "session", "valid"} {
		t.Run(field, func(t *testing.T) {
			writes := 0
			run := func(ctx context.Context, q zfs.PoolCreation) zfs.CreationReport {
				if q.Confirmed {
					writes++
					if q.Ticket != "revision" || q.Check != "expected" {
						t.Fatal("proof")
					}
					return zfs.CreationReport{Code: "complete"}
				}
				return zfs.CreationReport{Code: "preview", Ticket: "revision", Check: "expected"}
			}
			f := poolCreationFrame{Owner: "session", Change: zfs.PoolCreation{Name: "tank", Mode: "convert", PoolID: "1", Vdev: "2", Groups: []zfs.PoolGroup{{Kind: "single", Members: []zfs.PoolDisk{{Name: "sda", Target: "first"}}}}}}
			r := f.apply(t.Context(), run)
			f.Change.Confirmed = true
			f.Change.Ticket = r.Ticket
			f.Change.Check = r.Check
			other := f
			switch field {
			case "check":
				other.Change.Check = "different"
			case "mode":
				other.Change.Mode = "extend"
			case "pool":
				other.Change.PoolID = "3"
			case "group":
				other.Change.Vdev = "4"
			case "disk":
				other.Change.Groups = []zfs.PoolGroup{{Kind: "single", Members: []zfs.PoolDisk{{Name: "sda", Target: "second"}}}}
			case "session":
				other.Owner = "other"
			}
			result := other.apply(t.Context(), run)
			if (field == "valid") != (result.Code == "complete") || f.apply(t.Context(), run).Code != "changed" || writes > 1 {
				t.Fatal(result, writes)
			}
		})
	}
}
