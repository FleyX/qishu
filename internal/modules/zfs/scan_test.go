package zfs

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestScanEvidence(t *testing.T) {
	v := record{Name: "tank", State: "ONLINE", GUID: "123456789", Config: "8"}
	s := scan(v)
	if !s.Idle() || s.State != "NONE" {
		t.Fatal(s)
	}
	v.GUID = "123456788"
	if scan(v).Revision == s.Revision {
		t.Fatal("reused identity")
	}
	v.Stats = json.RawMessage(`{"function":"SCRUB","state":"FINISHED","start_time":"12","end_time":"23","errors":"0","examined":"50","to_examine":"100"}`)
	s = scan(v)
	if !s.Idle() || s.Started != 12 || s.Ended != 23 || *s.Errors != 0 || *s.Examined != 50 || *s.Total != 100 {
		t.Fatal(s)
	}
	b, _ := json.Marshal(s)
	if strings.Contains(string(b), v.GUID) {
		t.Fatal("identity leak")
	}
	for _, raw := range []string{`{"function":"RESILVER","state":"SCANNING"}`, `{"function":"SCRUB","state":"SCANNING","scrub_pause":"12"}`, `{"function":"SCRUB","state":"FINISHED","err_scrub_state":"ERRORSCRUBBING"}`, `{"function":"SCRUB","state":"FINISHED","rebuild_stats":{"path":{"state":"ACTIVE"}}}`, `{"function":"SCRUB","state":"???","errors":"private"}`, `null`} {
		v.Stats = json.RawMessage(raw)
		if scan(v).Idle() {
			t.Fatal(raw)
		}
	}
	if h := history("2026-01-01.00:00:00 zpool scrub tank\n2026-01-01.00:00:00 zpool scrub tank secret\n2026-01-01.00:00:00 zpool scrub other", "tank"); len(h) != 1 || h[0] != "2026-01-01T00:00:00Z" {
		t.Fatal(h)
	}
}

func TestErrorScanIdle(t *testing.T) {
	for state, want := range map[string]bool{"": false, "NONE": true, "FINISHED": true, "CANCELED": true, "ERRORSCRUBBING": false, "UNKNOWN": false} {
		s := scan(record{Name: "tank", State: "ONLINE", GUID: "42", Config: "8", Stats: json.RawMessage(`{"function":"SCRUB","state":"FINISHED","err_scrub_state":"` + state + `"}`)})
		if s.Idle() != want {
			t.Fatal(state)
		}
	}
}
