package shadow_test

import (
	"os"
	"qishu/internal/modules/directories"
	"qishu/internal/modules/identities"
	"qishu/internal/modules/shares"
	"strings"
	"testing"
)

// 只允许专用的离线来宾使用真实原生回调。
func TestGuest(t *testing.T) {
	args, _ := os.ReadFile("/proc/cmdline")
	if os.Getenv("QISHU_GUEST") != "shadow" || !strings.Contains(string(args), " qishu_shadow_test=1") {
		t.Skip("requires isolated guest")
	}
	m := shares.Native()
	m.ExportProof = directories.ExportProof
	m.IdentityProof = identities.ShareProof
	apply := func(q shares.Request, want string) shares.Result {
		t.Helper()
		r := m.Apply(t.Context(), strings.Repeat("a", 64), q)
		if r.Code != want {
			t.Fatalf("%s expected %s, got %s (%+v)", q.Action, want, r.Code, r.ShadowCheck)
		}
		return r
	}
	inspect := func() shares.Result { return apply(shares.Request{Action: "preview"}, "preview") }
	r := inspect()
	if r.SMB.State != "managed" || r.SMB.Service != "active" {
		t.Fatalf("SMB %+v", r.SMB)
	}
	s := shares.Share{Name: "books", Path: "/srv/data", Writers: "alice", CreateMask: "0640", DirectoryMask: "0750", Shadow: "detect"}
	q := shares.Request{Action: "shareCreate", Share: &shares.ShareChange{Revision: r.ShareRevision, Value: s}}
	if state := os.Getenv("QISHU_EXPECT"); state != "" {
		r = apply(q, "invalid")
		if r.ShadowCheck == nil || r.ShadowCheck.State != state || r.Ticket != "" {
			t.Fatalf("expected %s, got %+v", state, r.ShadowCheck)
		}
		return
	}
	r = apply(q, "preview")
	if r.ShadowCheck == nil || r.ShadowCheck.Count != 1 || r.ShadowCheck.Skipped != 1 {
		t.Fatalf("unexpected check %+v", r.ShadowCheck)
	}
	q.Ticket = r.Ticket
	q.Confirmed = true
	q.ConfirmTarget = s.Name
	apply(q, "ok")
	if got := inspect().Shares; len(got) != 1 || got[0].Shadow != "auto-0123456789abcdef" {
		t.Fatal("share not persisted")
	}
}
