package remotes

import (
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLifecycle(t *testing.T) {
	root := t.TempDir()
	calls := 0
	m := Manager{uid: uint32(os.Getuid()), dir: filepath.Join(root, "managed"), external: filepath.Join(root, "external"), run: func(_ context.Context, name, body string) bool {
		calls++
		return calls == 1 && name == "bucket" && strings.Contains(body, "newSecret")
	}}
	owner := strings.Repeat("a", 64)
	apply := func(q Request, want string) Result {
		t.Helper()
		r := m.Apply(t.Context(), owner, q)
		b, _ := json.Marshal(r)
		if want == "ok" && (r.Items == nil || q.Confirmed && len(r.Items) != 0) {
			t.Fatal("invalid result items")
		}
		if r.Code != want || strings.Contains(string(b), "Secret") {
			t.Fatalf("unexpected result %s", r.Code)
		}
		return r
	}
	confirm := func(q Request) Request {
		t.Helper()
		q.Ticket = apply(q, "preview").Ticket
		q.Confirmed = true
		q.AllowWake = q.Action == "test"
		return q
	}
	write := func(path, body string) {
		t.Helper()
		if e := os.WriteFile(path, []byte(body), 0600); e != nil {
			t.Fatal(e)
		}
	}
	list := Request{Action: "list"}
	write(m.external, "[other]\ntype = box\ntoken = externalSecret\n")
	ext := apply(list, "ok").Items[0]
	if !ext.External {
		t.Fatal("missing ownership")
	}
	apply(Request{Action: "unlink", Name: ext.Name, Version: ext.Version}, "conflict")
	q := Request{Action: "create", Provider: "s3", Name: "Other", User: "id", Region: "test", Endpoint: "https://example.invalid", Secret: "oldSecret"}
	apply(q, "conflict")
	q.Name = "bucket"
	c := confirm(q)
	if m.Apply(t.Context(), strings.Repeat("b", 64), c).Code != "conflict" {
		t.Fatal("owner")
	}
	apply(c, "conflict")
	c = confirm(q)
	m.grants[c.Ticket] = grant{binding: m.grants[c.Ticket].binding, until: time.Now().Add(-time.Minute)}
	apply(c, "conflict")
	c = confirm(q)
	apply(c, "ok")
	apply(c, "conflict")
	apply(q, "conflict")
	q.Action = "update"
	q.Secret = "newSecret"
	q.Version = apply(list, "ok").Items[0].Version
	c = confirm(q)
	path := filepath.Join(m.dir, "bucket.conf")
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	write(path+".tmp", string(raw))
	if e = os.Rename(path+".tmp", path); e != nil {
		t.Fatal(e)
	}
	apply(c, "conflict")
	q.Version = apply(list, "ok").Items[0].Version
	c = confirm(q)
	links := filepath.Join(m.dir, "links.json")
	write(links, `{"bucket":["copy.timer"]}`)
	apply(c, "conflict")
	q.Version = apply(list, "ok").Items[0].Version
	if apply(q, "preview").Items[0].Tasks[0] != "copy.timer" {
		t.Fatal("impact")
	}
	apply(confirm(q), "ok")
	test := Request{Action: "test", Name: q.Name, Version: apply(list, "ok").Items[0].Version}
	c = confirm(test)
	c.AllowWake = false
	apply(c, "conflict")
	if calls != 0 {
		t.Fatal("unexpected probe")
	}
	apply(confirm(test), "ok")
	apply(confirm(test), "failed")
	test.Action = "unlink"
	apply(confirm(test), "conflict")
	write(links, "{}")
	test.Version = apply(list, "ok").Items[0].Version
	apply(confirm(test), "ok")
	if len(apply(list, "ok").Items) != 1 {
		t.Fatal("unexpected inventory")
	}
	write(path, "[bucket]\ntype = local\n")
	apply(list, "unavailable")
}
func TestProviders(t *testing.T) {
	for _, provider := range []string{"drive", "onedrive", "webdav", "sftp"} {
		q := Request{Action: "create", Name: "demo", Provider: provider, User: "user", Secret: "synthetic", Endpoint: "https://example.invalid"}
		switch provider {
		case "sftp":
			q.Endpoint = "example.invalid:22"
		case "drive", "onedrive":
			q.User, q.Endpoint = "", ""
			if provider == "onedrive" {
				q.DriveID, q.DriveType = "id", "personal"
			}
			q.Secret = `{"token_type":"Bearer","access_token":"synthetic","refresh_token":"synthetic","expiry":"2000-01-01T00:00:00Z"}`
			if q.Valid() {
				t.Fatal("expired")
			}
			q.Secret = strings.Replace(q.Secret, "2000", "2099", 1)
		}
		if !q.Valid() {
			t.Fatal(provider)
		}
		q.Secret += "\n[other]"
		if q.Valid() {
			t.Fatal("injection")
		}
	}
}

func TestExternalType(t *testing.T) {
	root := t.TempDir()
	m := Manager{uid: uint32(os.Getuid()), dir: filepath.Join(root, "managed"), external: filepath.Join(root, "external")}
	for _, tc := range []struct{ body, want string }{
		{"[demo]\n", "unavailable"},
		{"[demo]\nuser = name\n[second]\ntype = box", "unavailable"},
		{"[demo]\ntype = box\n[second]\n# type = ftp", "unavailable"},
		{"[demo]\ntype =   ", "unavailable"},
		{"[demo]\ntype = box value", "unavailable"},
		{"[demo]\ntype = box\ntype = box", "unavailable"},
		{"[demo]\ntype = box\nTYPE = ftp", "unavailable"},
		{"[demo]\r\ntype = box\r\n[second]\n; comment\ntype=ftp", "ok"},
	} {
		if err := os.WriteFile(m.external, []byte(tc.body), 0600); err != nil {
			t.Fatal(err)
		}
		r := m.Apply(t.Context(), strings.Repeat("a", 64), Request{Action: "list"})
		if r.Code != tc.want || tc.want == "ok" && len(r.Items) != 2 {
			t.Errorf("unexpected inventory for %q: %s", tc.body, r.Code)
		}
	}
}
