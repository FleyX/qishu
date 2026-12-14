package auth

import (
	"context"
	"strings"
	"testing"
	"time"

	"qishu/internal/modules/directories"
	"qishu/internal/modules/environment"
)

func TestPermissionJob(t *testing.T) {
	for _, kind := range []string{"cancel", "exit", "missing", "reported"} {
		t.Run(kind, func(t *testing.T) {
			s, _ := fixture(t)
			s.policy.Mode = "native"
			token := signedIn(t, s, "test")
			ctx := t.Context()
			_, err := s.Submit(ctx, token, func(ctx context.Context, _ bool, _ *environment.Rescan) (environment.Snapshot, error) {
				<-ctx.Done()
				return environment.Snapshot{}, ctx.Err()
			})
			if err != nil {
				t.Fatal(err)
			}
			q := directories.Request{Action: "adjust", Path: "/data/private", Mode: "0020", Remove: "0000", Scope: "directories", Confirmed: true, Ticket: strings.Repeat("a", 26)}
			start, release := make(chan struct{}), make(chan struct{})
			steps := 0
			s.DirectoryOperation = func(work context.Context, f directories.Frame) directories.Result {
				if !f.Valid() || f.Query.Target != q.Path {
					t.Error("invalid frame")
				}
				if f.Query.Discard {
					return directories.Result{Code: "ok"}
				}
				r := directories.Result{Code: "more", Summary: &directories.Summary{Changed: 3, Remaining: 3}, Ticket: strings.Repeat("b", 26)}
				if !f.Query.Step {
					return r
				}
				steps++
				close(start)
				select {
				case <-release:
				case <-work.Done():
				}
				switch kind {
				case "reported":
					r.Code = "unknown"
					r.Summary.Unknown = 1
					r.Summary.Remaining = 2
				case "missing":
					return directories.Result{Code: "unknown"}
				default:
					r.Summary.Success = 1
					r.Summary.Remaining = 2
				}
				return r
			}
			submit := func(password, confirm string) (directories.Result, error) {
				return s.Directories(ctx, token, "loopback", password, confirm, q)
			}
			if _, err := submit("synthetic", "/other"); err != Confirmation {
				t.Fatal(err)
			}
			if _, err := submit("wrong-password", q.Path); err == nil {
				t.Fatal("password accepted")
			}
			result, err := submit("synthetic", q.Path)
			if err != nil || result.Code != "queued" {
				t.Fatal(err, result)
			}
			<-start
			s.scans.mu.Lock()
			done := s.scans.permissions.done
			s.scans.mu.Unlock()
			switch kind {
			case "exit":
				s.StopScans()
			case "cancel":
				if err = s.CancelScan(ctx, token, result.Operation); err != nil {
					t.Fatal(err)
				}
			default:
				close(release)
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("blocked")
			}
			s.StopScans()
			rows, err := s.Operations(ctx, token, "")
			if err != nil || len(rows) != 2 || rows[0].ID != result.Operation || steps != 1 {
				t.Fatal(err, rows, steps)
			}
			row := rows[0]
			if row.Summary.Remaining != 2 {
				t.Fatal(row.Summary)
			}
			switch kind {
			case "exit":
				if row.Status != "interrupted" || row.Summary.Success != 1 {
					t.Fatal(row)
				}
			case "cancel":
				if row.Status != "cancelled" || row.Summary.Success != 1 {
					t.Fatal(row)
				}
			default:
				if row.Status != "unknown" || row.Summary.Unknown != 1 {
					t.Fatal(row)
				}
			}
		})
	}
}
