package zfs

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestDeleteSafety(t *testing.T) {
	q := DeleteRequest{Name: "tank/a", Recursive: true}
	for _, name := range []string{"tank", "tank/..", "-test/a", "tank/a@s", "tank/a,b", "tank//a"} {
		if (DeleteRequest{Name: name}).Valid() {
			t.Fatal(name)
		}
	}
	raw := "tank filesystem 1 10 no none - - - -\ntank/a filesystem 2 9 no none - - - -\ntank/a/v volume 3 8 - none - - - -\ntank/a@s snapshot 4 1 - - 0 off - -\ntank/ab filesystem 5 0 no none - - - -"
	read := func(q DeleteRequest, s string) deletion {
		var rows []string
		for line := range strings.SplitSeq(s, "\n") {
			rows = append(rows, strings.ReplaceAll(line+" none on off off off off 0 0 128 on standard - - 5", " ", "\t"))
		}
		d, e := parseDelete(q, strings.Join(rows, "\n"), "sda")
		if e != nil {
			t.Fatal(e)
		}
		return d
	}
	d := read(q, raw)
	if d.Code != "preview" || len(d.Items) != 3 {
		t.Fatal(d)
	}
	if read(DeleteRequest{Name: q.Name}, raw).Code != "blocked" {
		t.Fatal("implicit recursion")
	}
	for _, pair := range [][2]string{{"0 off - -", "1 off - -"}, {"0 off - -", "0 off tank/ab -"}, {"9 no", "9 yes"}, {"8 - none", "8 - full"}} {
		if read(q, strings.Replace(raw, pair[0], pair[1], 1)).Code != "blocked" {
			t.Fatal(pair)
		}
	}
	q.Confirmed = true
	q.Version = d.Version
	q.ConfirmName = q.Name
	writes := 0
	apply := func(context.Context, DeleteRequest, deletion) { writes++ }
	for _, changed := range []string{strings.Replace(raw, "2 9", "6 9", 1), raw + "\ntank/a@n snapshot 7 1 - - 0 off - -", raw + "\ntank/a/b filesystem 7 1 no none - - - -", strings.Replace(raw, "0 off - -", "1 off - -", 1)} {
		result := runDelete(t.Context(), q, func(context.Context, DeleteRequest) (deletion, error) { return read(q, changed), nil }, apply)
		if result.Code != "changed" || writes != 0 {
			t.Fatal(result)
		}
	}
	result := runDelete(t.Context(), q, func(context.Context, DeleteRequest) (deletion, error) {
		if writes == 0 {
			return read(q, raw), nil
		}
		return read(q, "tank filesystem 1 10 no none - - - -\ntank/a filesystem 2 9 no none - - - -\ntank/a/v volume 6 8 - none - - - -"), nil
	}, apply)
	if writes != 1 || result.Code != "unknown" || result.Items[0].State != "present" || result.Items[1].State != "unknown" || result.Items[2].State != "deleted" {
		t.Fatal(result)
	}
	review := DeleteRequest{Name: q.Name, Review: map[string]string{"tank/a": "2", "tank/a/v": "3"}, PoolID: d.PoolID, Recursive: true}
	result = runDelete(t.Context(), review, func(context.Context, DeleteRequest) (deletion, error) {
		return read(q, "tank filesystem 1 10 no none - - - -"), nil
	}, apply)
	if result.Code != "ok" || writes != 1 {
		t.Fatal(result)
	}
	review.Confirmed = true
	if review.Valid() {
		t.Fatal("review must never write")
	}
}

func TestDeleteBinding(t *testing.T) {
	p := Pool{guid: "5", Name: "tank", State: "ONLINE", Scan: &Scan{GUID: "5", Revision: "config"}, Nodes: []Node{{guid: "6", Position: "data.0.0", Kind: "disk", Disk: "sdb", State: "ONLINE"}}}
	raw := "guid\t5\nbootfs\t-\nreadonly\toff\naltroot\t-"
	first, e := deleteBinding(p, "disk", raw)
	if e != nil {
		t.Fatal(e)
	}
	for _, r := range []string{strings.Replace(raw, "5", "6", 1), strings.Replace(raw, "-", "tank/root", 1), strings.Replace(raw, "off", "on", 1), raw + "alt", raw + "\nguid\t5"} {
		if _, err := deleteBinding(p, "disk", r); err == nil {
			t.Fatal(r)
		}
	}
	if v, _ := deleteBinding(p, "other", raw); v == first {
		t.Fatal("device")
	}
	p.Nodes[0].guid = "7"
	if v, err := deleteBinding(p, "disk", raw); err != nil || v == first {
		t.Fatal("vdev GUID")
	}
	p.Nodes[0].guid = ""
	if _, err := deleteBinding(p, "disk", raw); err == nil {
		t.Fatal("missing GUID")
	}
	p.Nodes[0].guid = "6"
	p.Nodes = append(p.Nodes, p.Nodes[0])
	if _, err := deleteBinding(p, "disk", raw); err == nil {
		t.Fatal("duplicate GUID")
	}
	p.Nodes = p.Nodes[:1]
	p.Nodes[0].Position = "data.0.1"
	if v, _ := deleteBinding(p, "disk", raw); v == first {
		t.Fatal("topology")
	}
}
func TestDeleteGrants(t *testing.T) {
	var g DeleteGrants
	now := time.Now()
	f := DeleteFrame{Owner: strings.Repeat("a", 64), DeleteRequest: DeleteRequest{Name: "tank/a"}}
	f.Version = g.issue(f, "revision", now)
	other := f
	other.Owner = strings.Repeat("b", 64)
	if g.consume(other, now) != "" || g.consume(f, now) != "revision" || g.consume(f, now) != "" {
		t.Fatal("session or replay")
	}
	f.Version = g.issue(f, "revision", now)
	if g.consume(f, now.Add(2*time.Minute)) != "" {
		t.Fatal("expired")
	}
	f.Version = g.issue(f, "revision", now)
	f.Recursive = true
	if g.consume(f, now) != "" {
		t.Fatal("scope")
	}
	f.Version = g.issue(f, "revision", now)
	f.Name = "tank/b"
	if g.consume(f, now) != "" {
		t.Fatal("name")
	}
}
func TestOversizeDeleteNeverWrites(t *testing.T) {
	q := DeleteRequest{Name: "tank/a", Confirmed: true, ConfirmName: "tank/a", Version: strings.Repeat("f", 64)}
	d := deletion{DeleteResult: DeleteResult{Code: "preview", Version: q.Version}}
	for i := 0; i < 1000; i++ {
		d.Items = append(d.Items, DeleteItem{Name: strings.Repeat("a", 200)})
	}
	r := runDelete(t.Context(), q, func(context.Context, DeleteRequest) (deletion, error) { return d, nil }, func(context.Context, DeleteRequest, deletion) { t.Fatal("write") })
	if r.Code != "tooLarge" || r.Version != "" || len(r.Items) != 0 {
		t.Fatal(r.Code)
	}
}
