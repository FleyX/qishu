package services

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestUnloadedAlias(t *testing.T) {
	m := Native()
	m.run = func(_ context.Context, args ...string) (string, error) {
		if args[0] == "list-unit-files" {
			return "alias.service alias -", nil
		}
		return "real.service loaded active running", nil
	}
	r := m.list(t.Context())
	if len(r.Units) != 2 || r.Units[0].Active != "unknown" || r.Units[0].Sub != "unknown" {
		t.Fatal(r)
	}
}

func TestTaskEvidence(t *testing.T) {
	const name = "qishu-nightly.service"
	const timer = "qishu-nightly.timer"
	const raw = "Id=qishu-nightly.timer\nUnit=qishu-nightly.service\nFragmentPath=/etc/systemd/system/qishu-nightly.timer\nDropInPaths=\nNeedDaemonReload=no\nLoadState=loaded\n"
	if !matchesTimer(raw, timer, name) || matchesTimer(strings.Replace(raw, name, "other.service", 1), timer, name) {
		t.Fatal("timer ownership")
	}
	for _, n := range []string{name, "qishu-backup-agent.service", "qishu-helper.service"} {
		if d := describe(n, evidence{}); d.Reason != "protected" || len(d.Actions) != 0 {
			t.Fatal(d)
		}
	}
	if d := describe(name, evidence{"task": "yes"}); d.Reason != "task" || len(d.Actions) != 0 {
		t.Fatal(d)
	}
}

func TestInstallScope(t *testing.T) {
	const body = "[Service]\nExecStart=/bin/true\n[Install]\nWantedBy=multi-user.target\n"
	if !simpleInstall(body) {
		t.Fatal("simple install")
	}
	for _, s := range []string{"[Install]\nAlso=other.service\n" + body, "[Install] \nAlias=x.service\n" + body, body + "Also=extra.service\n", "# " + strings.Replace(body, "\n[Install]", "\n# [Install]", 1)} {
		if simpleInstall(s) {
			t.Fatal(s)
		}
	}
}

func TestFileAndLinkTrust(t *testing.T) {
	uid := uint32(os.Getuid())
	root := t.TempDir()
	const name = "demo.service"
	path := root + "/" + name
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(path, []byte("body"), 0600))
	if _, data, ok := pinnedFile(path, uid); !ok || string(data) != "body" {
		t.Fatal("file")
	}
	must(os.Chmod(root, 0777))
	if trustedDir(root, uid) || bootLinks(root, name, path, "disabled", uid) {
		t.Fatal("writable directory")
	}
	must(os.Chmod(root, 0700))
	outside := t.TempDir() + "/indirect"
	must(os.Symlink(path, outside))
	if _, _, ok := pinnedFile(outside, uid); ok {
		t.Fatal("symlink")
	}
	must(os.Link(path, root+"/hard"))
	if _, _, ok := pinnedFile(path, uid); ok {
		t.Fatal("hard link")
	}
	must(os.Remove(root + "/hard"))
	if !bootLinks(root, name, path, "disabled", uid) {
		t.Fatal("disabled")
	}
	must(os.Mkdir(root+"/multi-user.target.wants", 0700))
	must(os.Symlink(path, root+"/multi-user.target.wants/"+name))
	if !bootLinks(root, name, path, "enabled", uid) {
		t.Fatal("enabled")
	}
	must(os.Symlink(outside, root+"/extra.service"))
	if bootLinks(root, name, path, "enabled", uid) {
		t.Fatal("indirect link")
	}
}
