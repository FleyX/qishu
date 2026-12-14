package identities

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json/v2"
	"os"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"
)

func (q Request) samba() bool {
	switch q.Action {
	case "sambaCreate", "sambaDisable", "sambaEnable", "sambaPassword", "sambaDelete":
		return true
	}
	return false
}
func (q Request) validSamba() bool {
	if !validName.MatchString(q.Name) || !ordinary(q.ID) || q.Primary != "" || len(q.Extra) > 0 || q.Login || q.Home || (q.Ticket != "" && len(q.Ticket) != 26) {
		return false
	}
	p := q.SambaPassword
	if q.Ticket != "" && (q.Action == "sambaCreate" || q.Action == "sambaPassword") {
		return len(p) >= 8 && len(p) <= 128 && utf8.ValidString(p) && !strings.ContainsAny(p, "\r\n\x00")
	}
	return p == ""
}
func (q Request) allowedSamba(state string) bool {
	switch state {
	case "absent":
		return q.Action == "sambaCreate"
	case "enabled", "disabled":
		return q.Action == "sambaDelete" || q.Action == "sambaPassword" || q.Action == "sambaDisable" && state == "enabled" || q.Action == "sambaEnable" && state == "disabled"
	}
	return false
}

type sambaRecord struct {
	State    string `json:"state"`
	Revision string `json:"revision"`
	Matches  bool   `json:"matches"`
}
type sambaRecords map[string]sambaRecord

func (r sambaRecords) lookup(name string) sambaRecord {
	if r == nil {
		return sambaRecord{State: "unknown"}
	}
	if v, ok := r[name]; ok {
		return v
	}
	return sambaRecord{State: "absent"}
}

type sambaBackend interface {
	read(context.Context, Request) (sambaRecords, error)
	change(context.Context, Request, string) error
}

func (m *Manager) sambaInventory(ctx context.Context, users []User) {
	records, err := m.samba.read(ctx, Request{})
	if err != nil {
		records = nil
	}
	for i := range users {
		users[i].Samba = records.lookup(users[i].Name).State
	}
}
func (m *Manager) changeSamba(ctx context.Context, q Request, before sambaRecord, revision [32]byte) Result {
	err := m.samba.change(ctx, q, before.Revision)
	records, e := m.samba.read(ctx, q)
	local, readErr := m.host.read()
	if e != nil || readErr != nil || local.conflict || revision != local.revision {
		return Result{Code: "unknown"}
	}
	a := records.lookup(q.Name)
	if a.State == "unknown" {
		return Result{Code: "unknown"}
	}
	r := Result{Samba: a.State, ID: q.ID}
	want := before.State
	switch q.Action {
	case "sambaCreate", "sambaEnable":
		want = "enabled"
	case "sambaDelete":
		want = "absent"
	case "sambaDisable":
		want = "disabled"
	}
	if q.Action == "sambaCreate" && a.State == "disabled" {
		r.Applied = append(r.Applied, "sambaCreated")
	}
	if a.State != want || q.Action != "sambaPassword" {
		r.check("sambaState", a.State == want)
	}
	if q.SambaPassword != "" {
		r.check("sambaPassword", a.Matches)
	}
	return r.finish(err)
}

type nativeSamba struct{}

//go:embed samba.py
var sambaScript string

func sambaTrusted() bool {
	for _, path := range []string{"/etc/samba", "/var/lib/samba", "/var/lib/samba/private"} {
		if trustedDir(path) != nil {
			return false
		}
	}
	if _, e := readFile("/etc/samba/smb.conf"); e != nil {
		return false
	}
	// 被动查询不能让 Samba 在空目录初始化新的数据库。
	for _, file := range []string{"secrets.tdb", "passdb.tdb"} {
		st, e := os.Lstat("/var/lib/samba/private/" + file)
		if e != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Sys().(*syscall.Stat_t).Uid != 0 || st.Sys().(*syscall.Stat_t).Nlink != 1 {
			return false
		}
	}
	return true
}
func (nativeSamba) read(ctx context.Context, q Request) (sambaRecords, error) {
	if !sambaTrusted() {
		return nil, unsafe
	}
	c := cmd(ctx, "/usr/bin/python3", "-I", "-c", sambaScript, "read", q.Name, "")
	c.Stdin = strings.NewReader(q.SambaPassword)
	var out bytes.Buffer
	c.Stdout = &out
	var data sambaRecords
	if c.Run() != nil || json.Unmarshal(out.Bytes(), &data, json.RejectUnknownMembers(true)) != nil || data == nil {
		return nil, unsafe
	}
	return data, nil
}
func (nativeSamba) change(ctx context.Context, q Request, revision string) error {
	if !sambaTrusted() {
		return unsafe
	}
	c := cmd(ctx, "/usr/bin/python3", "-I", "-c", sambaScript, q.Action, q.Name, strconv.Itoa(q.ID))
	c.Stdin = strings.NewReader(revision + "\n" + q.SambaPassword)
	return c.Run()
}
