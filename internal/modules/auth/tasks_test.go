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
