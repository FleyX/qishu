package helper

import (
	"context"
	"encoding/json/v2"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"qishu/internal/modules/disks"
)

func TestDiskFrame(t *testing.T) {
	now := time.Now()
	f := diskFrame{Check: disks.Check{Name: "sda", Test: "short", Fingerprint: strings.Repeat("a", 64), Confirmed: true, Ticket: "forged"}, Owner: strings.Repeat("b", 64), Deadline: now.Add(taskTimeout)}
	encode := func() string {
		b, err := json.Marshal(f)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	good := encode()
	kind, body, err := readFrame(strings.NewReader("disk " + good))
	if err != nil || kind != "disk" || string(body) != good {
		t.Fatal(kind, err)
	}
	parsed, ok := parseDisk(body, now)
	if !ok || parsed.Check != f.Check || parsed.Owner != f.Owner {
		t.Fatal(parsed)
	}
	// 未签发的票据在查盘前拒绝。
	if r := (disks.Grants{}).Run(t.Context(), parsed.Check, parsed.Owner); r.Code != "changed" {
		t.Fatal(r)
	}
	for _, bad := range []string{good + good, strings.Replace(good, "{", `{"extra":1,`, 1), strings.Replace(good, `"name"`, `"path":"/dev/sda","name"`, 1), strings.Replace(good, "sda", "../sda", 1), strings.Replace(good, "true", "false", 1)} {
		if _, ok := parseDisk([]byte(bad), now); ok {
			t.Fatal("accepted malformed frame")
		}
	}
	for _, delta := range []time.Duration{-time.Second, 0, taskTimeout + time.Nanosecond} {
		f.Deadline = now.Add(delta)
		if _, ok := parseDisk([]byte(encode()), now); ok {
			t.Fatal(delta)
		}
	}
	if _, _, err := readFrame(strings.NewReader("disk " + strings.Repeat("x", 1020))); err == nil {
		t.Fatal("oversized frame")
	}
}

func TestDiskDeadlineReleasesHelper(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slot := make(chan struct{}, 1)
		blocked := make(chan struct{})
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		calls := 0
		work := func() disks.Result { calls++; <-blocked; return disks.Result{Code: "ok"} }
		if r := runDisk(ctx, slot, work); r.Code != "unknown" {
			t.Fatal(r)
		}
		if r := runDisk(t.Context(), slot, work); r.Code != "unavailable" {
			t.Fatal(r)
		}
		close(blocked)
		synctest.Wait()
		if calls != 1 {
			t.Fatal(calls)
		}
		if r := runDisk(t.Context(), slot, work); r.Code != "ok" {
			t.Fatal(r)
		}
	})
}

func TestMountDeadlineKeepsDeviceExclusive(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		slot := make(chan struct{}, 1)
		release := make(chan struct{})
		ctx, cancel := context.WithTimeout(t.Context(), taskTimeout)
		defer cancel()
		calls := 0
		slow := func() disks.MountResult {
			calls++
			<-release
			return disks.MountResult{Code: "ok"}
		}
		if r := runMount(ctx, slot, slow); r.Code != "unknown" {
			t.Fatal(r)
		}
		if r := runMount(t.Context(), slot, slow); r.Code != "unavailable" {
			t.Fatal(r)
		}
		smart := func() disks.Result { calls++; return disks.Result{Code: "ok"} }
		if r := runDisk(t.Context(), slot, smart); r.Code != "unavailable" {
			t.Fatal(r)
		}
		close(release)
		synctest.Wait()
		if r := runMount(ctx, slot, slow); r.Code != "unknown" || calls != 1 {
			t.Fatal(r, calls)
		}
		if r := runDisk(t.Context(), slot, smart); r.Code != "ok" || calls != 2 {
			t.Fatal(r, calls)
		}
		if r := runMount(t.Context(), slot, slow); r.Code != "ok" || calls != 3 {
			t.Fatal(r, calls)
		}
	})
}
