package auth

import (
	"qishu/internal/config"
	"testing"
	"time"
)

func TestNotificationAccess(t *testing.T) {
	s, _ := fixture(t)
	ctx := t.Context()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	owner := signedIn(t, s, "test")
	must(s.Manage(ctx, owner, "loopback", Mutation{Action: "create", Role: "admin", Username: "other", NewPassword: "synthetic", Password: "synthetic", Confirmed: true, ConfirmUsername: "other"}))
	other := signedIn(t, s, "other")
	must(s.Notify(ctx, "all", "status"))
	must(s.Notify(ctx, "admin", "restricted"))
	must(s.RecordDelivery(ctx, "webhook", "failed", "https://secret.invalid"))
	records, err := s.Deliveries(ctx, owner, 0)
	must(err)
	if len(records) != 3 || records[0].Reason != "unavailable" {
		t.Fatal(records)
	}
	for range 2 {
		must(s.MarkRead(ctx, other, 1))
	}
	restored := New(s.db, config.Config{})
	restored.now = s.now
	box, err := restored.Inbox(ctx, other, 0)
	must(err)
	if box.Unread != 1 || len(box.Items) != 2 || !box.Items[1].Read {
		t.Fatal(box)
	}
	box, err = s.Inbox(ctx, owner, 2)
	must(err)
	if box.Unread != 2 || len(box.Items) != 1 || box.Items[0].Read {
		t.Fatal(box)
	}
	users, err := s.Accounts(ctx, owner)
	must(err)
	for _, u := range users {
		if u.Username == "other" {
			must(s.Manage(ctx, owner, "loopback", Mutation{Action: "switch", ID: u.ID, Username: u.Username, Role: "admin", Confirmed: true}))
		}
	}
	if _, err = s.Inbox(ctx, other, 0); err != Unauthorized {
		t.Fatal(err)
	}
	other = signedIn(t, s, "other")
	box, err = s.Inbox(ctx, other, 0)
	must(err)
	if box.Unread != 0 || len(box.Items) != 1 || box.Items[0].Content != "status" {
		t.Fatal(box)
	}
	if err = s.MarkRead(ctx, other, 2); err != Missing {
		t.Fatal(err)
	}
	if _, err = s.Deliveries(ctx, other, 0); err != Forbidden {
		t.Fatal(err)
	}
	_, err = s.db.Exec("DROP TABLE audit_events")
	must(err)
	if err = s.MarkRead(ctx, owner, 1); err == nil {
		t.Fatal("missing audit")
	}
	box, err = s.Inbox(ctx, owner, 0)
	must(err)
	if box.Unread != 2 {
		t.Fatal(box)
	}
}

func TestNotificationRetention(t *testing.T) {
	for _, days := range []int{90, 1} {
		s, now := fixture(t)
		ctx := t.Context()
		if days == 1 {
			s = New(s.db, config.Config{NotificationDays: 1, IdleSeconds: 7200, LifetimeSeconds: 604800, FailureLimit: 5})
			s.now = func() time.Time { return *now }
		}
		if err := s.Notify(ctx, "all", "status"); err != nil {
			t.Fatal(err)
		}
		*now = now.Add(time.Duration(days) * 24 * time.Hour)
		token := signedIn(t, s, "test")
		for _, want := range []int{1, 0} {
			box, err := s.Inbox(ctx, token, 0)
			if err != nil || len(box.Items) != want || int(box.Unread) != want {
				t.Fatal(box, err)
			}
			records, err := s.Deliveries(ctx, token, 0)
			if err != nil || len(records) != want {
				t.Fatal(records, err)
			}
			if err = s.pruneNotifications(ctx); err != nil {
				t.Fatal(err)
			}
			var count int
			if err = s.db.QueryRow("SELECT (SELECT count(*) FROM notifications)+(SELECT count(*) FROM deliveries)+(SELECT count(*) FROM notification_receipts)").Scan(&count); err != nil || count != 3*want {
				t.Fatal(count, err)
			}
			*now = now.Add(time.Millisecond)
		}
	}
}
