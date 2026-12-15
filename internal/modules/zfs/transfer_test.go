package zfs

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestTransferModes(t *testing.T) {
	for mode, want := range map[string]string{"upgrade": "upgrade demo", "normal": "import -N -d /dev/example 7", "readonly": "import -N -d /dev/example -o cachefile=none -o readonly=on 7", "temporary": "import -N -d /dev/example -o cachefile=none 7", "export": "export demo", "destroy": "destroy demo"} {
		q := Transfer{Name: "demo", ID: "7", Mode: mode, AllowWake: true}
		if !q.Valid() || strings.Join(q.args([]string{"/dev/example"}), " ") != want {
			t.Fatal(mode)
		}
		q.AllowWake = false
		if q.Valid() {
			t.Fatal("wake")
		}
	}
	for _, q := range []Transfer{{Mode: "scan"}, {Mode: "scan", Confirmed: true, AllowWake: true}, {Mode: "force", Name: "demo", ID: "7", AllowWake: true}, {Mode: "normal", Name: "-f", ID: "7", AllowWake: true}} {
		if q.Valid() {
			t.Fatal(q)
		}
	}
}
func TestTransferIdentity(t *testing.T) {
	raw := "pool: demo\nid: 7\nstate: ONLINE\nconfig:\n demo ONLINE\n  mirror-0 ONLINE\n    wwn-one ONLINE\n    wwn-two ONLINE\n"
	pools, ok := candidates(raw)
	if !ok || len(pools) != 1 || len(pools[0].Members) != 2 {
		t.Fatal(pools)
	}
	q := Transfer{Name: "demo", ID: "7"}
	for _, other := range []TransferPool{{Name: "demo", ID: "8"}, {Name: "new", ID: "7"}, pools[0]} {
		if _, ok := selectTransfer(append(pools, other), q, false); ok {
			t.Fatal(other)
		}
	}
	for _, bad := range []string{"logs", "wwn-third OFFLINE", "/tmp/demo ONLINE"} {
		if _, ok := candidates(raw + bad); ok {
			t.Fatal(bad)
		}
	}
	if !transferIdle(record{}, "on") || transferIdle(record{}, "off") || transferIdle(record{Stats: []byte("null")}, "on") {
		t.Fatal("missing txg")
	}
}
func TestTransferDependencies(t *testing.T) {
	raw := "demo\t7\tfilesystem\tno\toff\toff\t/mnt/demo\t-"
	for replace, want := range map[string]string{"no": "mounted", "off": "shared", "filesystem": "busy", "/mnt/demo": "blocked"} {
		if _, code := transferDatasets("demo", strings.Replace(raw, replace, "yes", 1)); code != want {
			t.Fatal(code)
		}
	}
	if paths, code := transferDatasets("demo", raw); code != "" || len(paths) != 1 {
		t.Fatal(code)
	}
}

func TestTransferFinalApproval(t *testing.T) {
	for _, scenario := range []string{"revoked", "tasks", "shared", "dependencyDigest", "topology", "expired", "member", "poolGUID", "reflow", "disconnect", "ok"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			var steps []string
			admin, connected, member := true, true, true
			target := TransferPool{ID: "7", Readonly: "off"}
			tree := topology{pool: record{GUID: target.ID, State: "ONLINE", Config: "5"}}
			identity := tree.identity()
			deps, code := "original", ""
			allowed := transferAllowed(ctx, func(context.Context) func() bool {
				steps = append(steps, "approve")
				if !admin {
					return nil
				}
				member = scenario != "member"
				switch scenario {
				case "poolGUID":
					tree.pool.GUID = "8"
				case "reflow":
					tree.pool.Expansion = []byte(blockedReflows[0])
				}
				return func() bool { return connected }
			}, "revision", "original", func() (transferProof, string) {
				steps = append(steps, "scan")
				switch scenario {
				case "revoked":
					admin = false
				case "tasks", "shared":
					code = scenario
				case "dependencyDigest":
					deps = "other"
				}
				proof := transferProof{revision: "revision", members: []func() bool{func() bool {
					steps = append(steps, "member")
					if scenario == "expired" {
						cancel()
					}
					connected = scenario != "disconnect"
					return member
				}}}
				if scenario == "topology" {
					proof.revision = "other"
				}
				return proof, ""
			}, func() (string, string) {
				steps = append(steps, "dependencies")
				return deps, code
			}, func() bool {
				steps = append(steps, "pool")
				return tree.idleTarget(target, identity)
			})
			want := "scan dependencies approve member pool"
			switch scenario {
			case "topology":
				want = "scan"
			case "tasks", "shared", "dependencyDigest":
				want = "scan dependencies"
			case "revoked":
				want = "scan dependencies approve"
			case "member":
				want = "scan dependencies approve member"
			}
			if allowed != (scenario == "ok") || strings.Join(steps, " ") != want {
				t.Fatalf("allowed=%v steps=%v", allowed, steps)
			}
		})
	}
}

func TestTransferServiceEvidence(t *testing.T) {
	p := TransferPool{Name: "demo", ID: "12345678"}
	paths := []string{"/srv/data set"}
	for _, line := range []string{"WorkingDirectory=/srv/data set", "RequiresMountsFor=/srv/data set/sub", "ExecStart=/usr/bin/job --pool=demo", "ExecStart=/usr/bin/job --guid=12345678", "What=demo/fs", "ExecStart=/bin/x /dev/zvol/demo/data"} {
		if !referencesPool(line, p, paths) {
			t.Fatal(line)
		}
	}
	const cfg = "LoadState=loaded\nEnvironment=QISHU_MODE=native QISHU_CONFIG=/etc/qishu/panel/config.json QISHU_BACKUP_DIR=/var/backups/qishu QISHU_BACKUP_KEEP=7\nExecStart={ path=/usr/local/bin/qishu ; argv[]=/usr/local/bin/qishu backup-run ; ignore_errors=no ; start_time=[n/a] ; stop_time=[n/a] ; pid=0 ; code=(null) ; status=0/0 }"
	if !independentBackup(cfg, p, paths) || referencesPool("ExecStart=/bin/job --pool=demo2", p, paths) {
		t.Fatal("independent")
	}
	if staticUnit(cfg) != staticUnit(strings.Replace(cfg, "pid=0", "pid=12345678", 1)) || staticUnit(cfg) == staticUnit(strings.Replace(cfg, "KEEP=7", "KEEP=8", 1)) {
		t.Fatal("revision")
	}
	for _, bad := range []string{strings.Replace(cfg, "/var/backups/qishu", "/srv/data", 1), cfg + "\nEnvironmentFiles=/etc/default/job", strings.Replace(cfg, "backup-run", "custom", 1)} {
		if independentBackup(bad, p, paths) {
			t.Fatal("unsafe backup")
		}
	}
	if independentBackup(cfg, p, []string{"/var/backups"}) {
		t.Fatal("overlap")
	}
	for _, path := range []string{`/srv/data\040set/sub`, `/srv/data\134set`, `/srv/data\011set`, `/srv/data\012set`} {
		mounts := "1 0 8:1 / " + path + " rw - ext4 /dev/test rw"
		if transferMounts(mounts, p, []string{"/srv/data set", "/srv/data\\set", "/srv/data\tset", "/srv/data\nset"}) != "mounted" {
			t.Fatal(path)
		}
	}
}
