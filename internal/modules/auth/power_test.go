package auth

import (
	"context"
	"strings"
	"testing"

	"qishu/internal/modules/power"
)

func TestOfflinePowerNotification(t *testing.T) {
	s, _ := fixture(t)
	token := signedIn(t, s, "test")
	s.PowerOperation = func(ctx context.Context, f power.Frame) power.Result {
		if !f.Valid() || f.Query.Action != "status" {
			t.Fatal("unexpected request")
		}
		return power.Result{Code: "status", Plan: &power.Plan{ID: strings.Repeat("e", 64), At: 12345, Action: "reboot", State: "added"}}
	}
	for range 2 {
		if err := s.reconcilePower(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	box, err := s.Inbox(t.Context(), token, 0)
	if err != nil || box.Unread != 1 || !strings.Contains(box.Items[0].Content, "新增活动业务") {
		t.Fatal(box, err)
	}
}
