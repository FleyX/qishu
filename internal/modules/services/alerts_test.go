package services

import "testing"

func TestServiceObservations(t *testing.T) {
	for _, name := range []string{"a@.service", "a*roll.service", "../b.service", "x.timer", "a b.service"} {
		if AlertName(name) {
			t.Fatal(name)
		}
	}
	if !AlertName(`demo@a\x2db.service`) {
		t.Fatal("escaped instance")
	}
	for _, tc := range []struct {
		props string
		want  State
	}{
		{"ActiveState=failed", Failed},
		{"ActiveState=active\nSubState=running", Healthy},
		{"ActiveState=inactive\nSubState=dead\nType=simple", Stopped},
		{"ActiveState=inactive\nSubState=dead\nType=oneshot\nResult=success\nExecMainCode=1\nExecMainStatus=0", Healthy},
		{"ActiveState=inactive\nSubState=dead\nType=oneshot\nResult=success", ""},
		{"ActiveState=activating", ""},
		{"ActiveState=inactive\nSubState=dead", ""},
	} {
		out := map[string]Observation{}
		parseObservations("Id=test.service\nLoadState=loaded\n"+tc.props+"\n\nId=missing.service\nLoadState=not-found\nActiveState=inactive\nSubState=dead\nType=simple", out)
		if out["test.service"].State != tc.want || out["missing.service"].State != "" {
			t.Fatal(tc, out)
		}
	}
}
