package auth

import (
	"qishu/internal/modules/shares"
	"strings"
	"testing"
)

func TestExportProtectsPanelState(t *testing.T) {
	s, _ := fixture(t)
	token := signedIn(t, s, "test")
	s.policy.DataDir = "/srv/storage/private"
	for _, p := range []string{"/srv/storage", "/srv/storage/private", "/srv/storage/private/logs"} {
		q := shares.Request{Action: "exportCreate", Export: &shares.ExportChange{Version: strings.Repeat("a", 64), Export: shares.Export{Path: p, Clients: []shares.Client{{Address: "192.0.2.20"}}}}}
		if _, err := s.Share(t.Context(), token, "loopback", "", q); err != Forbidden {
			t.Fatal(p, err)
		}
	}
}
