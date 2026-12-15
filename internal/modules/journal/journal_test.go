package journal

import (
	"strings"
	"testing"
)

func TestCombinedFilter(t *testing.T) {
	const line = `{"__REALTIME_TIMESTAMP":"1234567","_SYSTEMD_UNIT":"qishu-demo.service","PRIORITY":"6","MESSAGE":"password=synthetic\n<b>"}` + "\n"
	f := Filter{Text: "password=", Service: "qishu-demo.service", Level: "6", Since: 1234, Until: 1234}
	if !f.Valid() {
		t.Fatal(f)
	}
	data := line + strings.Replace(line, "1234567", "1235000", 1) + strings.Replace(line, "1234567", "1233999", 1) + strings.Replace(line, "demo", "other", 1) + strings.Replace(line, `"6"`, `"7"`, 1) + strings.Replace(line, "password", "other", 1)
	out, limited, err := scan(strings.NewReader(data), f)
	if err != nil || limited || out.Truncated || len(out.Entries) != 1 || out.Entries[0].Message != "password=synthetic\n<b>" || out.Entries[0].At.UnixMicro() != 1234567 {
		t.Fatal(out, err)
	}
	out, limited, err = scan(strings.NewReader(strings.Repeat(line, 201)), f)
	if err != nil || !limited || !out.Truncated || len(out.Entries) != 200 {
		t.Fatal(err)
	}
	for _, bad := range []Filter{{Level: "8"}, {Since: 3, Until: 1}, {Service: "../a.service"}, {Text: strings.Repeat("x", 257)}} {
		if bad.Valid() {
			t.Fatal(bad)
		}
	}
	if _, _, err = scan(strings.NewReader("broken\n"), f); err == nil {
		t.Fatal("broken")
	}
}

func TestLongJournalMessages(t *testing.T) {
	line := func(message string) string {
		return `{"__REALTIME_TIMESTAMP":"1234567","MESSAGE":"` + message + `"}` + "\n"
	}
	message := strings.Repeat("x", 39996) + "tail"
	filter := Filter{Text: "tail"}
	for _, tc := range []struct {
		name, input string
		count       int
		truncated   bool
	}{
		{"single", line(message), 1, false},
		{"split", line(message[:39998]) + line(message[39998:]), 0, false},
		{"oversized", line(message) + line(strings.Repeat("x", 512<<10)+"tail"), 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, limited, err := scan(strings.NewReader(tc.input), filter)
			if err != nil || limited != tc.truncated || out.Truncated != tc.truncated || len(out.Entries) != tc.count {
				t.Fatalf("entries=%d limited=%t truncated=%t err=%v", len(out.Entries), limited, out.Truncated, err)
			}
			if tc.count == 1 && out.Entries[0].Message != message {
				t.Fatal("message changed")
			}
		})
	}
}
