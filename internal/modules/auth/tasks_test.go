package auth

import (
	"context"
	"strings"
	"testing"
	"time"

	"qishu/internal/modules/tasks"
)

func TestTaskAuthorization(t *testing.T) {
	s, now := fixture(t)
	token := signedIn(t, s, "test")
	ctx := t.Context()
	m := TaskChange{Action: "save", Confirmed: true, Draft: tasks.Draft{Name: "qishu-demo.timer", User: "root"}}
	check := func(want error) {
		t.Helper()
		_, e := s.TaskEditor(ctx, token, "loopback", m)
		if e != want {
			t.Fatalf("want %v got %v", want, e)
		}
	}
	check(Confirmation)
	m.Password = "synthetic"
	m.ConfirmName = "qishu-other.timer"
	check(Confirmation)
	m.ConfirmName = m.Draft.Name
	m.Password = "bad"
	check(Denied)
	m.Password = "synthetic"
	check(nil)
	m.Draft.User = "tester"
	m.Version = "r123"
	m.Password = ""
	check(Confirmation)
	*now = now.Add(8 * 24 * time.Hour)
	check(Unauthorized)
}

func TestScheduleAuthorization(t *testing.T) {
	s, now := fixture(t)
	token := signedIn(t, s, "test")
	name := "qishu-snap_backup.timer"
	m := TaskChange{Action: "saveSchedule", Draft: tasks.Draft{Name: name}, Confirmed: true, Version: "ticket", ConfirmName: name, Password: "synthetic"}
	grant := func() { s.snapshotAction("schedule:"+token, m.Version, true) }
	check := func(want error) {
		t.Helper()
		if _, err := s.TaskEditor(t.Context(), token, "loopback", m); err != want {
			t.Fatalf("want %v got %v", want, err)
		}
	}
	check(Confirmation)
	grant()
	s.ResetSchedule(token)
	check(Confirmation)
	grant()
	m.ConfirmName = "qishu-snap_other.timer"
	check(Confirmation)
	m.ConfirmName = name
	check(Confirmation)
	grant()
	m.Password = "wrong"
	check(Denied)
	grant()
	m.Password = "synthetic"
	*now = now.Add(3 * time.Minute)
	check(Confirmation)
	grant()
	check(nil)
	check(Confirmation)
	grant()
	*now = now.Add(8 * 24 * time.Hour)
	check(Unauthorized)
}

func TestReplicationAuthorization(t *testing.T) {
	s, now := fixture(t)
	ctx := t.Context()
	admin := signedIn(t, s, "test")
	if err := s.Manage(ctx, admin, "loopback", Mutation{Action: "create", Role: "reader", Username: "other", NewPassword: "synthetic"}); err != nil {
		t.Fatal(err)
	}
	m := TaskChange{Action: "previewReplication", Replication: &tasks.Replication{Source: "tank", Target: "backup/copy"}}
	check := func(token string, want error) {
		t.Helper()
		if _, err := s.TaskEditor(ctx, token, "loopback", m); err != want {
			t.Fatalf("want %v got %v", want, err)
		}
	}
	preview := m
	m = TaskChange{Action: "listReplication"}
	check(signedIn(t, s, "other"), Forbidden)
	m.Password = "synthetic"
	check(admin, Invalid)
	m = preview
	check(signedIn(t, s, "other"), Forbidden)
	m.Schedule = &tasks.SnapshotSchedule{}
	check(admin, Invalid)
	m.Schedule = nil
	m.Action = "scheduleReplication"
	m.Confirmed = true
	m.Draft = tasks.Draft{Calendar: "daily", Revision: "ticket"}
	check(admin, Confirmation)
	m.ConfirmName = "backup/copy"
	m.Password = "wrong"
	check(admin, Denied)
	*now = now.Add(8 * 24 * time.Hour)
	check(admin, Unauthorized)
}

func TestManualReplicaAlert(t *testing.T) {
	for _, kind := range []string{"replica", "drill"} {
		t.Run(kind, func(t *testing.T) { checkManualAlert(t, kind) })
	}
}

func checkManualAlert(t *testing.T, kind string) {
	s, now := fixture(t)
	token := signedIn(t, s, "test")
	p := defaultAlerts()
	p.Rules["task"] = AlertRule{true, 0, 0, "critical"}
	p.Routes["critical"] = Route{Inbox: true}
	p.Bypass = true
	if err := s.ChangeAlerts(t.Context(), token, p); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Second)
	unit := "qishu-" + kind + "_0123456789abcdef0123_123456789abc.service"
	s.TaskArchive.Now = s.now
	s.TaskArchive.ReplicaFailures = func(context.Context) ([]tasks.Evidence, error) {
		return []tasks.Evidence{{Service: unit, Runs: []tasks.Run{{ID: strings.Repeat("a", 32), Result: "failed", End: now.UnixMilli()}}}}, nil
	}
	for range 2 {
		ctx, cancel := context.WithCancel(t.Context())
		s.TaskArchive.Collect(ctx, nil, func(ctx context.Context) { s.ReconcileFailures(ctx); cancel() })
		cancel()
	}
	box, err := s.Inbox(t.Context(), token, 0)
	if err != nil || len(box.Items) != 1 || !strings.Contains(box.Items[0].Content, unit) {
		t.Fatal(box, err)
	}
}

func TestCredentialAuthorization(t *testing.T) {
	s, now := fixture(t)
	ctx := t.Context()
	admin := signedIn(t, s, "test")
	if err := s.Manage(ctx, admin, "loopback", Mutation{Action: "create", Role: "reader", Username: "other", NewPassword: "synthetic"}); err != nil {
		t.Fatal(err)
	}
	m := TaskChange{Action: "previewCredential", Credential: &tasks.Credential{Name: "vault", Operation: "test"}}
	check := func(token string, want error) {
		t.Helper()
		if _, err := s.TaskEditor(ctx, token, "loopback", m); err != want {
			t.Fatalf("want %v got %v", want, err)
		}
	}
	check(signedIn(t, s, "other"), Forbidden)
	m.Replication = &tasks.Replication{Source: "a", Target: "b/copy"}
	check(admin, Invalid)
	m.Replication = nil
	m.Credential.HostKey = "/etc/hosts"
	check(admin, Invalid)
	m.Credential.HostKey = ""
	m.Action = "applyCredential"
	check(admin, Invalid)
	m.Confirmed = true
	m.Draft.Revision = "ticket"
	check(admin, nil)
	*now = now.Add(8 * 24 * time.Hour)
	check(admin, Unauthorized)
}

func TestDrillAuthorization(t *testing.T) {
	s, now := fixture(t)
	ctx := t.Context()
	admin := signedIn(t, s, "test")
	if err := s.Manage(ctx, admin, "loopback", Mutation{Action: "create", Role: "reader", Username: "other", NewPassword: "synthetic"}); err != nil {
		t.Fatal(err)
	}
	m := TaskChange{Action: "previewDrill", Replication: &tasks.Replication{Direction: "drill", Source: "vault", Target: "vault@s"}}
	check := func(token string, want error) {
		t.Helper()
		if _, err := s.TaskEditor(ctx, token, "loopback", m); err != want {
			t.Fatalf("want %v got %v", want, err)
		}
	}
	check(signedIn(t, s, "other"), Forbidden)
	m.Action = "runDrill"
	m.Confirmed = true
	m.Draft.Revision = "ticket"
	grant := func() { s.snapshotAction("drill:"+admin, "ticket", true) }
	grant()
	s.ResetDrill(admin)
	check(admin, Confirmation)
	grant()
	if _, err := s.TaskEditor(ctx, admin, "loopback", TaskChange{Action: "cancelDrill"}); err != nil {
		t.Fatal(err)
	}
	check(admin, Confirmation)
	grant()
	check(admin, nil)
	check(admin, Confirmation)
	grant()
	m.Action = "scheduleDrill"
	m.Confirmed = true
	m.Draft = tasks.Draft{Calendar: "daily", Revision: "ticket"}
	check(admin, Confirmation)
	*now = now.Add(8 * 24 * time.Hour)
	check(admin, Unauthorized)
}
