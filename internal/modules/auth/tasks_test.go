package auth

import (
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
