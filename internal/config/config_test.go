package config

import "testing"

func TestLoad(t *testing.T) {
	for _, tc := range []struct {
		listen, mode string
		valid        bool
	}{
		{"", "", true}, {"[::1]:8080", "native", true}, {"0.0.0.0:8080", "mock", false}, {"", "other", false},
	} {
		t.Setenv("QISHU_LISTEN", tc.listen)
		t.Setenv("QISHU_MODE", tc.mode)
		if _, err := Load(); (err == nil) != tc.valid {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}
