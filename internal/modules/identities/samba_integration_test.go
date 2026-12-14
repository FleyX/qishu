package identities

import (
	"crypto/rand"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// 仅在本票专用的临时 Debian 容器内执行，禁止绑定宿主的身份库或 Samba 配置。
func TestSambaIsolated(t *testing.T) {
	if os.Getenv("QISHU_SAMBA_FIXTURE") != "disposable-debian13" {
		t.Skip("requires disposable Samba container")
	}
	if _, err := os.Stat("/.dockerenv"); err != nil {
		t.Fatal("not in container")
	}
	marker, err := os.ReadFile("/run/qishu-samba-fixture")
	if err != nil || string(marker) != "disposable-debian13" {
		t.Fatal("missing fixture")
	}
	m := Native()
	ctx := t.Context()
	shadow, err := readFile("/etc/shadow")
	if err != nil {
		t.Fatal("shadow unavailable")
	}
	before, err := m.host.read()
	if err != nil {
		t.Fatal("local users unavailable")
	}
	connect := func(password string, want bool) {
		t.Helper()
		c := exec.CommandContext(ctx, "/usr/bin/smbclient", "//127.0.0.1/check", "-A", "/dev/stdin", "-c", "ls")
		c.Stdin = strings.NewReader("username = alex\npassword = " + password + "\n")
		b, err := c.CombinedOutput()
		if want && (err != nil || !strings.Contains(string(b), "evidence")) || !want && (err == nil || !strings.Contains(string(b), "NT_STATUS_")) {
			t.Fatalf("unexpected SMB login, want %t", want)
		}
	}
	change := func(action, password, want string) {
		t.Helper()
		f := Frame{Admin: true, Owner: strings.Repeat("a", 64), Query: Request{Action: action, Name: "alex", ID: 1301}}
		r := m.Apply(ctx, f)
		if r.Code != "preview" {
			t.Fatalf("%s preview: %s", action, r.Code)
		}
		f.Target = "alex"
		f.Query.Ticket = r.Ticket
		f.Query.SambaPassword = password
		r = m.Apply(ctx, f)
		if r.Code != "ok" || r.Samba != want {
			t.Fatalf("%s: %s %s", action, r.Code, r.Samba)
		}
		if sambaAbsent(ctx, "alex") != (want == "absent") {
			t.Fatal("incorrect Linux deletion guard")
		}
		t.Log(action, r.Samba)
	}
	old, newest := rand.Text(), rand.Text()
	connect(old, false)
	change("sambaCreate", old, "enabled")
	connect(old, true)
	change("sambaDisable", "", "disabled")
	connect(old, false)
	change("sambaPassword", newest, "disabled")
	connect(newest, false)
	change("sambaEnable", "", "enabled")
	connect(newest, true)
	connect(old, false)
	change("sambaPassword", old, "enabled")
	connect(newest, false)
	connect(old, true)
	change("sambaDelete", "", "absent")
	connect(old, false)
	after, err := m.host.read()
	fresh, e := readFile("/etc/shadow")
	if err != nil || e != nil || before.revision != after.revision || shadow != fresh {
		t.Fatal("Linux identity changed")
	}
	if _, err := os.Stat("/srv/check/evidence"); err != nil {
		t.Fatal("file removed")
	}
}
