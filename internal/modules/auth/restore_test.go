package auth

import (
	"encoding/base64"
	"encoding/json/v2"
	"qishu/internal/database/schema"
	"qishu/internal/modules/zfs"
	"strings"
	"testing"
)

func TestRestoreL3(t *testing.T) {
	for _, action := range []string{"rollback", "delete"} {
		t.Run(action, func(t *testing.T) {
			s, now := fixture(t)
			ctx := t.Context()
			token := signedIn(t, s, "test")
			a, err := s.account(ctx, schema.New(s.db), token)
			if err != nil {
				t.Fatal(err)
			}
			name := "tank/data@s"
			plan := zfs.RestorePlan{RestoreSpec: zfs.RestoreSpec{Source: name, Action: action}, Pool: "10", Identity: digest("data"), Version: digest("secret"), Items: []zfs.RestoreImpact{{Name: name, ID: "1"}}}
			b, err := json.Marshal(plan)
			if err != nil {
				t.Fatal(err)
			}
			receipt := base64.RawURLEncoding.EncodeToString(reviewCipher(a, token).Seal(nil, nil, b, []byte("restore-v1")))
			m := RestoreChange{Confirmed: true, Receipt: receipt, Password: "incorrect-private"}
			call := func() (RestoreReport, error) { return s.Restore(ctx, token, "local", m) }
			s.snapshotAction(token, receipt, true)
			if _, err = call(); err != Invalid {
				t.Fatal(err)
			}
			m.ConfirmName = name
			if _, err = call(); err != Denied {
				t.Fatal(err)
			}
			m.Password = "synthetic"
			if r, err := call(); err != nil || r.Code != "expired" {
				t.Fatal(r, err)
			}
			s.snapshotAction(token, receipt, true)
			if _, err = s.Restore(ctx, token, "local", RestoreChange{Cancel: true}); err != nil {
				t.Fatal(err)
			}
			if r, _ := call(); r.Code != "expired" {
				t.Fatal(r)
			}
			s.snapshotAction(token, receipt, true)
			if r, err := call(); err != nil || r.Code != "unavailable" {
				t.Fatal(r, err)
			}
			events, err := s.Audit(ctx, token, 0)
			if err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(events)
			if !strings.Contains(string(raw), action+"Snapshot") || strings.Contains(string(raw), "incorrect-private") || strings.Contains(string(raw), receipt) || strings.Contains(string(raw), "synthetic") {
				t.Fatal("audit")
			}
			*now = now.AddDate(0, 1, 0)
			if _, err = call(); err != Unauthorized {
				t.Fatal(err)
			}
		})
	}
}
