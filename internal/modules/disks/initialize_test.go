package disks

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// 模拟复核耗尽有效期、定时器尚未调度取消的窗口。
type expiredInitialization struct{ context.Context }

func (expiredInitialization) Deadline() (time.Time, bool) { return time.Unix(1, 0), true }

func TestInitializationBoundary(t *testing.T) {
	q := Initialization{Name: "sda", Target: strings.Repeat("a", 64)}
	if q.Valid() {
		t.Fatal("wake")
	}
	q.AllowWake = true
	if !q.Valid() {
		t.Fatal(q)
	}
	q.Confirmed = true
	if q.Valid() {
		t.Fatal("no ticket")
	}
	uuid := "11111111-1111-1111-1111-111111111111"
	if _, ok := markers("sda", 0, 4<<20, 512, []signature{{"ext4", "0x438", &uuid}, {"dos", "0x1fe", nil}}); ok {
		t.Fatal("mixed")
	}
	for _, kind := range []string{"zfs_member", "linux_raid_member", "crypto_LUKS", "LVM2_member", "gpt", "PMBR", "ext4", "xfs"} {
		if _, ok := markers("sda", 0, 4<<20, 512, []signature{{kind, "0x1fe", nil}}); ok {
			t.Fatal(kind)
		}
	}
}
func TestInitializationRegularFile(t *testing.T) {
	for _, kind := range []string{"ext4", "gpt", "dos"} {
		t.Run(kind, func(t *testing.T) {
			if _, e := os.Stat("/usr/sbin/wipefs"); e != nil {
				t.Skip(e)
			}
			f, e := os.CreateTemp(t.TempDir(), "image")
			if e != nil {
				t.Fatal(e)
			}
			defer f.Close()
			const size = 32 << 20
			if e = f.Truncate(size); e != nil {
				t.Fatal(e)
			}
			cmd := exec.Command("mkfs.ext4", "-q", f.Name())
			if kind != "ext4" {
				cmd = exec.Command("sfdisk", f.Name())
				cmd.Stdin = strings.NewReader("label: " + kind + "\n,16M\n")
			}
			if cmd.Err != nil {
				t.Skip(cmd.Err)
			}
			if e = cmd.Run(); e != nil {
				t.Fatal(e)
			}
			ss, e := signatures(t.Context(), f)
			if e != nil || len(ss) == 0 || ss[0].Type != kind {
				t.Fatal(e, ss)
			}
			ms, ok := markers("sda", 0, size, 512, ss)
			if !ok {
				t.Fatal(ss)
			}
			before, ok := signatureVersion(f, size, "original", ms)
			other, _ := signatureVersion(f, size, "replacement", ms)
			if !ok || before == other {
				t.Fatal("identity")
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if clearSignatures(ctx, f, ms) || clearSignatures(expiredInitialization{t.Context()}, f, ms) {
				t.Fatal("canceled")
			}
			after, _ := signatureVersion(f, size, "original", ms)
			if after != before || !clearSignatures(t.Context(), f, ms) {
				t.Fatal("write")
			}
			left, e := signatures(t.Context(), f)
			if e != nil || len(left) != 0 {
				t.Fatal(e, left)
			}
		})
	}
}
