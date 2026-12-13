package tasks

import (
	"fmt"
	"os"
	"testing"
)

func TestVersions(t *testing.T) {
	d := Draft{Script: "legacy", User: "root"}
	for i := 1; i <= 20; i++ {
		old := d
		d.Script = fmt.Sprint(i)
		d.User = "tester"
		expired := indexVersions(&d, old)
		if !validHistory(d) || d.Retain != 20 || len(versions(d)) != min(20, i+1) {
			t.Fatal(i)
		}
		if i == 20 && (len(expired) != 1 || expired[0] != "r"+hash("legacy")) {
			t.Fatal(expired)
		}
	}
	old := d
	d.Script = "19"
	d.Retain = 2
	d.History = "../fake"
	expired := indexVersions(&d, old)
	if len(expired) != 18 || versions(d)[0] != versionID(d) || versions(d)[1] != versionID(old) {
		t.Fatal("restore order")
	}
	old = d
	d.Script = ""
	d.Reference = "/opt/demo.sh"
	if len(indexVersions(&d, old)) != 0 || d.History != old.History {
		t.Fatal("reference")
	}
	for _, bad := range []string{",", "../", old.History + "," + old.History, "r" + hash("unknown")} {
		old.History = bad
		if validHistory(old) {
			t.Fatal(bad)
		}
	}
}
func TestRootBoundary(t *testing.T) {
	name := "qishu-demo.timer"
	for _, pair := range [][3]string{{"root", "tester", ""}, {"tester", "root", ""}, {"tester", "tester", "r" + hash("privileged")}} {
		old := Draft{Name: name, User: pair[0]}
		q := Request{Draft: Draft{Name: name, User: pair[1]}, Version: pair[2], Confirmed: true}
		for _, target := range []string{"", "qishu-other.timer", name} {
			q.AuthorizedTarget = target
			if authorized(q, old) != (target == name) {
				t.Fatal(pair, target)
			}
		}
	}
}

func TestProtectedContent(t *testing.T) {
	old := Draft{User: "tester", Script: "current", History: "n" + hash("current") + ",r" + hash("protected")}
	if authorized(Request{Draft: Draft{User: "tester", Script: "protected"}}, old) {
		t.Fatal("restored privileged version as ordinary edit")
	}
	if !authorized(Request{Draft: Draft{User: "tester", Script: "other"}}, old) {
		t.Fatal("ordinary edit")
	}
}

func TestStagedVersionIdentity(t *testing.T) {
	path := t.TempDir() + "/version"
	var created, collision os.FileInfo
	if !writeFile(path, "", "body", &created) || created == nil || !sameVersionFile(path, created) {
		t.Fatal("missing publication identity")
	}
	if writeFile(path, "", "body", &collision) || collision != nil || !sameVersionFile(path, created) {
		t.Fatal("adopted an existing file")
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if !writeFile(path, "", "body", &collision) || sameVersionFile(path, created) {
		t.Fatal("accepted identical replacement")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if sameVersionFile(path, collision) {
		t.Fatal("accepted permission change")
	}
}

func TestNoRunAsIdentity(t *testing.T) {
	q := Request{Action: "save", Confirmed: true, Draft: Draft{Name: "qishu-demo.timer"}}
	if Edit(t.Context(), q).Code != "identity" {
		t.Fatal("missing identity")
	}
}
