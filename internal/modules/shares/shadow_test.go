package shares

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestShadowCompatibility(t *testing.T) {
	const (
		good  = "tank/data@auto-0123456789abcdef-20240229-235959\t123\n"
		bare  = "tank/data@20260228-000000\t456\n"
		other = "tank/data@manual\t789\n"
	)
	for _, test := range []struct {
		data, format, want string
		count, skipped     int
	}{
		{"", "detect", "empty", 0, 0},
		{other, "detect", "naming", 0, 1},
		{strings.Replace(good, "0229", "0230", 1), "detect", "naming", 0, 1},
		{strings.Replace(good, "123\n", "0\n", 1), "detect", "unreadable", 0, 0},
		{strings.Replace(good, "tank/data", "tank/data/child", 1), "detect", "unreadable", 0, 0},
		{good + bare, "detect", "ambiguous", 0, 0},
		{good + bare, "utc", "ready", 1, 1},
		{good + other, "detect", "ready", 1, 1},
		{good, "auto-1234567890abcdef", "naming", 0, 1},
	} {
		r, n := shadowNames(test.data, "tank/data", test.format)
		if r.State != test.want || r.Count != test.count || r.Skipped != test.skipped || len(n) != r.Count {
			t.Errorf("%+v got %+v", test, r)
		}
	}
	const info = "12 1 0:12 / /srv/data rw - zfs tank/data rw\n"
	if shadowDataset(info, "/srv/data") != "tank/data" || shadowDataset(info, "/srv/data/sub") != "" || shadowDataset(info+info, "/srv/data") != "" || shadowDataset(strings.Replace(info, "zfs", "ext4", 1), "/srv/data") != "" {
		t.Fatal("mount boundary")
	}
}

func TestShadowConfirmation(t *testing.T) {
	m, q := managedFixture(t)
	q.Share.Value.Shadow = "detect"
	r := ShadowCheck{State: "empty"}
	proof := "old"
	m.shadowProbe = func(context.Context, Share) (ShadowCheck, string) { return r, proof }
	if got := m.Apply(t.Context(), owner, q); got.Code != "invalid" || got.Ticket != "" || got.ShadowCheck == nil || *got.ShadowCheck != r {
		t.Fatal("issued unusable preview")
	}
	r = ShadowCheck{State: "ready", Format: "auto-0123456789abcdef", Count: 1}
	c := confirmShare(t, m, q)
	proof = "replacement"
	if got := m.Apply(t.Context(), owner, c); got.Code != "conflict" {
		t.Fatal(got.Code)
	}
	c = confirmShare(t, m, q)
	c.Share.Value.Shadow = "utc"
	if got := m.Apply(t.Context(), owner, c); got.Code != "conflict" {
		t.Fatal(got.Code)
	}
	q.Share.Value.Shadow = "detect"
	c = confirmShare(t, m, q)
	if got := m.Apply(t.Context(), owner, c); got.Code != "ok" {
		t.Fatal(got.Code)
	}
	got := preview(t, m)
	if len(got.Shares) != 1 || got.Shares[0].Shadow != r.Format {
		t.Fatal("missing format")
	}
	b, _ := os.ReadFile(m.path(smbFile))
	if !strings.Contains(string(b), "shadow:format = auto-0123456789abcdef-%Y%m%d-%H%M%S") || !strings.Contains(string(b), "valid users = alice +team") {
		t.Fatal("unexpected configuration")
	}
	effective, _ := m.run(t.Context(), "testparm", "-sv", m.path(SMB))
	for _, bad := range []string{strings.Replace(effective, "shadow_copy2", "other", 1), strings.Replace(effective, ".zfs/snapshot", "other", 1), effective + "shadow:basedir = /\n", strings.Replace(effective, "[global]", "[global]\nshadow:snapdir = /", 1)} {
		if effectiveSMB(bad, got.Shares) {
			t.Fatal("unexpected VFS accepted")
		}
	}
	q.Action = "shareUpdate"
	q.Share.Revision = got.ShareRevision
	q.Share.Value.Shadow = ""
	r.State = "empty"
	if out := m.Apply(t.Context(), owner, confirmShare(t, m, q)); out.Code != "ok" {
		t.Fatal(out.Code)
	}
	b, _ = os.ReadFile(m.path(smbFile))
	if strings.Contains(string(b), "shadow") {
		t.Fatal("previous versions still enabled")
	}
}
