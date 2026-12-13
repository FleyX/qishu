package zfs

import (
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

const baseRows = "tank filesystem 1 1 no - - - - - off off - off - off on legacy off off off\ntank/data filesystem 2 2 no - - - - - off off - off - off on legacy off off off\ntank/data@old snapshot 3 3 - - 0 off - - - - - - - - - - - - -\ntank/other@new snapshot 9 7 - - 1 off - - - - - - - - - - - - -"
const newerRow = "\ntank/data@new snapshot 4 4 - - 0 off - - - - - - - - - - - - -"

func restoreFixture(action string) RestoreFrame {
	f := RestoreFrame{Owner: fingerprint("session")}
	f.Source = "tank/data@old"
	f.Action = action
	if action == "clone" {
		f.Target = "tank/check"
	}
	return f
}
func TestRestoreBoundedRollback(t *testing.T) {
	for _, scenario := range []string{"latest", "earlier", "replacement", "drift", "partial", "interrupted", "changedWrites", "badResult"} {
		t.Run(scenario, func(t *testing.T) {
			var g SnapshotGrants
			f := restoreFixture("rollback")
			raw := baseRows
			if scenario != "latest" {
				raw += newerRow
			}
			written := "12"
			data := map[string]string{"tank/data": "changed", "tank/data@old": "known", "tank/other@new": "unrelated"}
			read := func() (restoreView, error) {
				return parseRestore(f.RestoreSpec, "10", "binding", strings.ReplaceAll(raw, " ", "\t"), written, nil)
			}
			var cmds []string
			run := func(args ...string) error {
				cmds = append(cmds, strings.Join(args, " "))
				switch cmds[len(cmds)-1] {
				case "program -- tank - tank 1 tank/data 2 tank/data@new 4 tank/data@old 3 4 3 1 2":
					raw = baseRows
					if scenario == "partial" {
						raw += strings.Replace(newerRow, "@new", "@foreign", 1)
					}
					if scenario == "interrupted" {
						return errors.New("lost")
					}
				case "rollback tank/data@old":
					data["tank/data"] = data[args[1]]
					if scenario != "badResult" {
						written = "0"
					}
				default:
					t.Fatalf("unexpected command %q", args)
				}
				return nil
			}
			apply := func() RestoreResult { return g.restore(f, "10", false, read, run) }
			wake := apply()
			if wake.Code != "wake" || wake.Wake == "" {
				t.Fatal(wake)
			}
			f.Wake = wake.Wake
			p := apply()
			if p.Code != "preview" || apply().Code != "expired" {
				t.Fatal(p)
			}
			f.Wake = ""
			f.RestorePlan = p.RestorePlan
			f.Confirmed = true
			if apply().Code != "invalid" {
				t.Fatal("missing L3")
			}
			f.ConfirmName = f.Source
			switch scenario {
			case "replacement":
				raw = strings.Replace(raw, "snapshot 4", "snapshot 5", 1)
			case "drift":
				raw += strings.ReplaceAll(strings.Replace(newerRow, "@new", "@extra", 1), "4", "5")
			case "changedWrites":
				written = "13"
			}
			got := apply()
			switch scenario {
			case "replacement", "drift", "changedWrites":
				if got.Code != "changed" || len(cmds) != 0 {
					t.Fatal(got, cmds)
				}
			case "partial", "interrupted", "badResult":
				if got.Code != "unknown" || scenario != "badResult" && len(cmds) != 1 {
					t.Fatal(got, cmds)
				}
			default:
				if got.Code != "ok" || data["tank/data"] != "known" || data["tank/other@new"] != "unrelated" {
					t.Fatal(got, data)
				}
			}
			count := len(cmds)
			if apply().Code != "expired" {
				t.Fatal("replay")
			}
			f.Confirmed = false
			f.ConfirmName = ""
			f.Review = true
			f.Wake = apply().Wake
			review := apply()
			if scenario == "partial" && (len(review.Items) != 3 || review.Items[1].State != "missing" || review.Items[2].State != "extra") {
				t.Fatal(review)
			}
			if review.Code != "unknown" || len(cmds) != count {
				t.Fatal("unsafe review")
			}
		})
	}
}
func TestRestoreDependencies(t *testing.T) {
	ids := map[string]string{"4": "pending"}
	for _, row := range []string{"0 off -", "1 off -", "0 on -", "0 off tank/c"} {
		replicas := map[string]string{}
		if row == "0 off -" {
			replicas = ids
		}
		raw := baseRows + strings.Replace(newerRow, "0 off -", row, 1)
		v, e := parseRestore(restoreFixture("rollback").RestoreSpec, "10", "binding", strings.ReplaceAll(raw, " ", "\t"), "12", replicas)
		if e != nil || !v.blocked || len(v.Items) != 2 {
			t.Fatal(v, e)
		}
	}
}
func TestRestoreClone(t *testing.T) {
	f := restoreFixture("clone")
	var g SnapshotGrants
	raw := baseRows
	read := func() (restoreView, error) {
		return parseRestore(f.RestoreSpec, "10", "binding", strings.ReplaceAll(raw, " ", "\t"), "", nil)
	}
	n := 0
	run := func(args ...string) error {
		n++
		if args[0] != "clone" || !slices.Equal(args[len(args)-2:], []string{f.Source, f.Target}) || !slices.Contains(args, "readonly=on") || !slices.Contains(args, "org.qishu:restore="+fingerprint(f.Version)) {
			t.Fatal(args)
		}
		raw += "\ntank/check filesystem 7 8 no - - - - tank/data@old off off - off " + fingerprint(f.Version) + " on noauto legacy off off off"
		return nil
	}
	apply := func() RestoreResult { return g.restore(f, "10", true, read, run) }
	p := apply()
	if p.Code != "preview" {
		t.Fatal(p)
	}
	f.RestorePlan = p.RestorePlan
	f.Confirmed = true
	if got := apply(); got.Code != "ok" {
		t.Fatal(got)
	}
	f.Confirmed = false
	f.Review = true
	if apply().Code != "matched" {
		t.Fatal("review")
	}
	original := raw
	for _, attrs := range []string{"none off off off", "legacy on off off", "legacy off on off", "legacy off off on"} {
		raw = strings.TrimSuffix(original, "legacy off off off") + attrs
		if apply().Code != "unknown" {
			t.Fatal(attrs)
		}
	}
	raw = strings.Replace(original, "tank/data@old off", "tank/data@other off", 1)
	if apply().Code != "unknown" {
		t.Fatal("origin replaced")
	}
	f = restoreFixture("clone")
	if apply().Code != "conflict" || n != 1 {
		t.Fatal(n)
	}
}

func TestRestoreWakeKeepsTopologyChecks(t *testing.T) {
	p := Pool{Nodes: []Node{{Position: "data.0", Kind: "root"}, {Position: "data.0.0", Kind: "disk", Disk: "sda"}}}
	hdd := func(string) ([]byte, error) { return []byte("1\n"), nil }
	if safePool(p, hdd) || !checkedPool(p, hdd, true) {
		t.Fatal("rotational authorization")
	}
	p.Nodes = append(p.Nodes, Node{Position: "data.0.1", Kind: "mirror"})
	if checkedPool(p, hdd, true) {
		t.Fatal("incomplete topology")
	}
}

func TestRestoreBlockedTargets(t *testing.T) {
	f := restoreFixture("rollback")
	for _, name := range []string{"tank@root", "tank/data@old,new", "tank/data@old%new", "tank/../data@old", "tank/data@old@other"} {
		f.Source = name
		if f.Valid() {
			t.Fatal(name)
		}
	}
	f = restoreFixture("rollback")
	for _, row := range []string{
		strings.Replace(baseRows, "2 2 no", "2 2 yes", 1),
		strings.Replace(baseRows, "2 2 no - - - - - off", "2 2 no - - - - - on", 1),
		baseRows + strings.Replace(newerRow, "@new snapshot", "#new bookmark", 1),
		baseRows + strings.Replace(newerRow, "0 off -", "0 off tank/clone", 1),
	} {
		v, e := parseRestore(f.RestoreSpec, "10", "binding", strings.ReplaceAll(row, " ", "\t"), "1", nil)
		if e == nil && !v.blocked {
			t.Fatal(v)
		}
	}
}

func TestRestoreSharedReplicaValidation(t *testing.T) {
	script := RetentionBody + strings.Split(protectionReader, "print(")[0] + `
for size in (48,72):
    state=dict(anchor='a'*64, nonce='b'*size, base={'tank/data':dict(point='old',guid='3',dataset='9')},pending=dict(point='new',points={'tank/data':'4'},done={},resume=['tank/data','9','f'*64]),active='tank/data')
    ids={}
    protect_state(state,ids)
    assert set(ids)=={'3','4','tank/data@old','tank/data@new'}
    for change in [dict(anchor=None),dict(active='tank'),dict(base={'a':{'guid':'4'}}),dict(pending=dict(points={'a':'4'})),dict(pending=dict(state['pending'],resume=['tank/data','8','f'*64]))]:
        try:
            protect_state(state|change,{})
        except (TypeError,ValueError,KeyError):
            continue
        raise AssertionError()
`
	cmd := exec.Command("/usr/bin/python3", "-I", "-")
	cmd.Stdin = strings.NewReader(script)
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatal(e, string(out))
	}
	raw := strings.ReplaceAll(baseRows+newerRow, " ", "\t")
	v, e := parseRestore(restoreFixture("rollback").RestoreSpec, "10", "binding", raw, "12", map[string]string{"tank/data@new": "baseline"})
	if e != nil || !v.blocked || !v.Items[1].Replica {
		t.Fatal(v, e)
	}
	if signedRestoreID("18446744073709551615") != "-1" {
		t.Fatal("signed GUID")
	}
}
