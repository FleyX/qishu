package zfs

import (
	"context"
	"strings"
	"testing"
)

func TestKeyInput(t *testing.T) {
	q := KeyChange{Mode: "create", Name: "tank/vault", AllowWake: true}
	if !q.Valid("") || q.Valid("synthetic") {
		t.Fatal("preview")
	}
	q.Confirmed = true
	q.Ticket = strings.Repeat("a", 64)
	for _, bad := range []string{"", "short", "synthetic\n", "synthetic\r", "synthetic\x00", strings.Repeat("a", 513)} {
		if q.Valid(bad) {
			t.Fatal("secret")
		}
	}
	if !q.Valid("synthetic") {
		t.Fatal("confirmation")
	}
	q.AllowWake = false
	if q.Valid("synthetic") {
		t.Fatal("wake")
	}
	q.AllowWake = true
	for _, name := range []string{"tank", "-f", "tank/../tmp", "tank/a@b"} {
		q.Name = name
		if q.Valid("synthetic") {
			t.Fatal("target")
		}
	}
}

func TestKeyOperations(t *testing.T) {
	const root = "tank\t1\toff\t-\t-\tnone\tnone"
	const loaded = root + "\ntank/vault\t2\taes-256-gcm\ttank/vault\tavailable\tpassphrase\tprompt"
	locked := strings.Replace(loaded, "available", "unavailable", 1)
	pool := TransferPool{Name: "tank", ID: "123"}
	for _, c := range []struct{ mode, before, after, command string }{
		{"create", root, loaded, "create"}, {"load", locked, loaded, "load-key"}, {"unload", loaded, locked, "unload-key"}, {"change", loaded, loaded, "change-key"},
	} {
		for _, scenario := range []string{"ok", "denied", "member", "target", "failure", "lost", "expired", "changed", "verification"} {
			t.Run(c.mode+"/"+scenario, func(t *testing.T) {
				q := KeyChange{Mode: c.mode, Name: "tank/vault", AllowWake: true}
				scans, writes, checks := 0, 0, 0
				inspect := func() (keyProof, string) {
					scans++
					raw := c.before
					if writes > 0 {
						if scenario == "lost" {
							return keyProof{}, "unavailable"
						}
						raw = c.after
					}
					v, ok := parseKeys(q, pool, raw)
					if !ok {
						t.Fatal("parse")
					}
					return keyProof{view: v, pool: pool, devices: transferProof{members: []func() bool{func() bool { return scenario != "member" }}}, revision: fingerprint(raw)}, ""
				}
				ctx := t.Context()
				r := q.runKey(ctx, "", nil, inspect, nil, nil)
				if r.Code != "preview" {
					t.Fatal(r.Code)
				}
				q.Confirmed = true
				q.Ticket = r.Ticket
				if scenario == "changed" {
					q.Ticket = fingerprint("other")
				}
				secret := "synthetic"
				if c.mode == "unload" {
					secret = ""
				}
				approve := func(context.Context) func() bool {
					if scans != 2 {
						t.Fatal("order")
					}
					if scenario == "denied" {
						return nil
					}
					calls := 0
					return func() bool { calls++; return scenario != "expired" || calls < 2 }
				}
				execute := func(stdin string, args ...string) bool {
					if strings.Contains(strings.Join(args, " "), "synthetic") || stdin != secret+"\n" && secret != "" || secret == "" && stdin != "" {
						t.Fatal("input")
					}
					if args[0] == "load-key" && args[1] == "-n" {
						checks++
						return scenario != "verification"
					}
					writes++
					if args[0] != c.command || args[len(args)-1] != q.Name {
						t.Fatal("command")
					}
					return scenario != "failure"
				}
				r = q.runKey(ctx, secret, approve, inspect, func(keyProof) bool { return scenario != "target" }, execute)
				verify := c.mode == "change" || c.mode == "create"
				switch scenario {
				case "denied", "member", "target", "expired", "changed":
					if r.Code != "changed" || writes != 0 {
						t.Fatal(r.Code, writes)
					}
				case "failure", "lost":
					if r.Code != "unknown" || writes != 1 || scans != 3 || checks != 0 {
						t.Fatal(r.Code, writes, scans)
					}
				default:
					want := "complete"
					if scenario == "verification" && verify {
						want = "unknown"
					}
					if r.Code != want || writes != 1 || verify != (checks == 1) {
						t.Fatal(r.Code, writes, checks)
					}
				}
			})
		}
	}
	const nested = loaded + "\ntank/vault/nested\t3\taes-256-gcm\ttank/vault\tavailable\tpassphrase\tnone"
	for name, state := range map[string]string{"tank": "off", "tank/vault/nested": "available"} {
		v, ok := parseKeys(KeyChange{Name: name}, pool, nested)
		if !ok || v.report.State != state || v.managed || name != "tank" && v.report.Root != "tank/vault" {
			t.Fatal("native key status", name)
		}
	}
	for _, bad := range []string{strings.Replace(loaded, "prompt", "file:///etc/key", 1), strings.Replace(loaded, "\ttank/vault\tavailable", "\ttank\tavailable", 1), loaded + "\n" + root} {
		v, ok := parseKeys(KeyChange{Name: "tank/vault"}, pool, bad)
		if ok && v.permits("change") {
			t.Fatal("ownership")
		}
	}
}
