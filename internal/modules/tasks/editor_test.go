package tasks

import (
	"os"
	"os/user"
	"strings"
	"testing"
)

func TestEditorBoundaries(t *testing.T) {
	for _, name := range []string{"../qishu-a.timer", "qishu-x.service", "qishu-x.timer\n", "/etc/abc", "qishu-@.timer"} {
		if ValidName.MatchString(name) {
			t.Fatal(name)
		}
	}
	for _, path := range []string{"/opt/../test.sh", "/etc/test.sh", "/opt/x%u.sh", "/opt/test.sh\nUser=root", "/opt//test.sh"} {
		if pathPattern.MatchString(path) {
			t.Fatal(path)
		}
	}
	for _, calendar := range []string{"daily\nUnit=root.service", "daily\\", "%i", "--help\n"} {
		if calendarPattern.MatchString(calendar) {
			t.Fatal(calendar)
		}
	}
	for _, q := range []Request{{Action: "exec"}, {Action: "save", Draft: Draft{Name: "qishu-test.timer", User: "root"}, Confirmed: true}, {Action: "save", Draft: Draft{Name: "qishu-test.timer", User: "qishu"}, Confirmed: true}} {
		if got := Edit(t.Context(), q); got.Code != "invalid" && got.Code != "identity" {
			t.Fatal(got.Code)
		}
	}
}
func TestCalendar(t *testing.T) {
	for _, d := range []Draft{{Boot: 86401}, {Boot: 1, Calendar: "daily"}, {Boot: 2, Persistent: true}, {Calendar: "daily\nUser=root"}} {
		if r := preview(t.Context(), d); r.Code != "calendar" {
			t.Fatal(d, r)
		}
	}
	if r := preview(t.Context(), Draft{Boot: 60}); r.Code != "ok" || len(r.Times) != 0 {
		t.Fatal(r)
	}
	if _, e := os.Stat("/usr/bin/systemd-analyze"); e != nil {
		t.Skip("systemd-analyze unavailable")
	}
	for plan, count := range map[string]int{"minutely": 5, "*-*-* *:5:00": 5, "daily": 5, "Mon *-*-* 09:30": 5, "*-*-1 12:00": 5, "2090-01-01 12:00:00 UTC": 1, "2001-01-01": 0, "invalid": 0} {
		r := preview(t.Context(), Draft{Calendar: plan})
		if len(r.Times) != count || r.Zone == "" || (r.Code == "ok") != (count > 0) {
			t.Fatal(plan, r)
		}
	}
}
func TestIndependentUnits(t *testing.T) {
	d := Draft{Name: "qishu-test.timer", User: "tester", Calendar: "daily", Script: "echo synthetic-private"}
	f := d.render("1000:1000")
	for _, body := range f {
		if !strings.HasPrefix(body, header) || strings.Contains(body, d.Script) {
			t.Fatal("marker or script leak")
		}
	}
	if !strings.HasPrefix(d.path(), "/etc/qishu/tasks/") || !strings.Contains(f[units+d.Name], "Persistent=false") || !strings.Contains(f[units+d.service()], "User=1000\nGroup=1000\nNoNewPrivileges=yes\nLoadCredential=script:"+d.path()) {
		t.Fatal("unsafe defaults")
	}
	rev := revision(d, "1000:1000", "")
	d.Script += "\n"
	if rev == revision(d, "1000:1000", "") {
		t.Fatal("script conflict")
	}
	d.Reference = "/opt/test.sh"
	d.Script = ""
	if !strings.Contains(d.render("1000:1000")[units+d.service()], "ExecStart=/bin/sh /opt/test.sh\n") {
		t.Fatal("external script")
	}
}

func TestEditorIdle(t *testing.T) {
	p := map[string]string{"ActiveState": "failed", "Job": "", "ControlPID": "0", "MainPID": "0"}
	if !idle(p) {
		t.Fatal("completed failure")
	}
	p["ActiveState"] = "inactive"
	if !idle(p) {
		t.Fatal("inactive")
	}
	for key, v := range p {
		delete(p, key)
		if idle(p) {
			t.Fatal("missing", key)
		}
		for _, bad := range []string{"", "1", "activating"} {
			if bad == v {
				continue
			}
			p[key] = bad
			if idle(p) {
				t.Fatal(key, bad)
			}
		}
		p[key] = v
	}
}

func TestEditorAccounts(t *testing.T) {
	web := &user.User{Uid: "1001", Gid: "1001", Username: "qishu"}
	passwd := "tester:x:1000:1000::/:/bin/sh\nalias:x:1001:1000::/:/bin/sh\nother:x:1002:1001::/:/bin/sh\n"
	lookup := func(uid string) (*user.User, error) {
		a := &user.User{Uid: uid, Gid: "1000", Username: "tester"}
		if uid == "1001" {
			a.Username = "alias"
		}
		if uid == "1002" {
			a.Username = "other"
			a.Gid = "1001"
		}
		return a, nil
	}
	if got := localAccounts(passwd, web, lookup); len(got) != 1 || got["tester"] != "1000:1000" {
		t.Fatal(got)
	}
	for _, duplicate := range []string{"qishu:x:01000:1000::/:/bin/false", "tester:x:2000:2000::/:/bin/sh"} {
		if got := localAccounts(passwd+duplicate, web, lookup); len(got) != 0 {
			t.Fatal(got)
		}
	}
}
