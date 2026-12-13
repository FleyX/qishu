package zfs

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type Change struct {
	Action    string            `json:"action"`
	Name      string            `json:"name"`
	Values    map[string]string `json:"values"`
	Version   string            `json:"version,omitempty"`
	Confirmed bool              `json:"confirmed,omitempty"`
}

// 仅在 Helper 内保留分类摘要，不将系统标识或配置发给客户端。
type Baseline struct{ Pool, Target, Parent, Tree string }
type Report struct {
	Baseline Baseline `json:"-"`
	Code     string   `json:"code"`
	Version  string   `json:"version,omitempty"`
	Risk     bool     `json:"risk,omitempty"`
	Changes  []Impact `json:"changes,omitempty"`
}
type Impact struct {
	Name    string    `json:"name"`
	Before  *Property `json:"before,omitempty"`
	After   Property  `json:"after"`
	Actual  *Property `json:"actual,omitempty"`
	Matched bool      `json:"matched"`
}

var changeName = regexp.MustCompile("^[A-Za-z][A-Za-z0-9_.:-]*(/[A-Za-z0-9_][A-Za-z0-9_.-]*)+$")
var version = regexp.MustCompile("^[0-9a-f]{64}$")
var mountPath = regexp.MustCompile("^/(mnt|srv)(/[A-Za-z0-9_-]+)+$")

func number(v string) uint64 { n, _ := strconv.ParseUint(v, 10, 63); return n }
func validValue(k, v string) bool {
	switch k {
	case "quota", "reservation":
		return strconv.FormatUint(number(v), 10) == v
	case "compression":
		return slices.Contains([]string{"inherit", "off", "lz4", "gzip", "zstd"}, v)
	case "sync":
		return slices.Contains([]string{"inherit", "standard", "always", "disabled"}, v)
	case "atime", "readonly":
		return v == "inherit" || v == "on" || v == "off"
	case "mountpoint":
		return v == "inherit" || v == "none" || len(v) <= 240 && mountPath.MatchString(v)
	case "recordsize":
		n := number(v)
		return v == "inherit" || n >= 512 && n <= 131072 && n&(n-1) == 0 && strconv.FormatUint(n, 10) == v
	}
	return false
}
func (q Change) Valid() bool {
	if len(q.Name) > 255 || !changeName.MatchString(q.Name) || q.Values == nil {
		return false
	}
	if q.Action != "create" && (q.Action != "edit" || len(q.Values) == 0) {
		return false
	}
	if q.Confirmed != (q.Version != "") || q.Confirmed && !version.MatchString(q.Version) {
		return false
	}
	for k, v := range q.Values {
		if !validValue(k, v) || v == "inherit" && (q.Action != "edit" || len(q.Values) != 1) {
			return false
		}
	}
	return true
}
func (q Change) args() []string {
	a := []string{"set"}
	if q.Action == "create" {
		a = []string{"create", "-u"}
	} else if q.Values["mountpoint"] != "" {
		a = append(a, "-u")
	}
	for _, k := range slices.Sorted(maps.Keys(q.Values)) {
		v := q.Values[k]
		if v == "inherit" {
			return []string{"inherit", k, q.Name}
		}
		if q.Action == "create" {
			a = append(a, "-o")
		}
		if v == "0" {
			v = "none"
		}
		a = append(a, k+"="+v)
	}
	return append(a, q.Name)
}

type resource struct {
	GUID, Kind, Mounted, Canmount  string
	ShareNFS, ShareSMB, Encryption string
	RefReservation, RefQuota       string
	Limit, Count                   string
	Props                          map[string]Property
	Used, Available                uint64 `json:"-"`
}
type treeState struct {
	Identity string
	Tree     map[string]resource
}

func inherit(p Property, parent, name string) Property {
	if p.Source == "local" {
		p.Source = "inherited"
		p.From = parent
	}
	if p.Name == "mountpoint" && strings.HasPrefix(p.Value, "/") {
		p.Value = path.Join(p.Value, path.Base(name))
	}
	return p
}
func (d resource) private() bool {
	return d.ShareNFS == "off" && d.ShareSMB == "off" && d.Encryption == "off"
}

func (q Change) plan(s treeState) Report {
	reject := Report{Code: "unsafe"}
	parent := path.Dir(q.Name)
	base := s.Tree[parent]
	target, exists := s.Tree[q.Name]
	create := q.Action == "create"
	if create == exists || base.Kind != "filesystem" || !create && target.Kind != "filesystem" {
		return Report{Code: "conflict"}
	}
	if create {
		if base.Available == 0 {
			return Report{Code: "capacity"}
		}
		for name := parent; name != "."; name = path.Dir(name) {
			d := s.Tree[name]
			if !d.private() {
				return reject
			}
			if d.Limit != "none" && number(d.Count) >= number(d.Limit) {
				return Report{Code: "capacity"}
			}
		}
	}
	keys := slices.Sorted(maps.Keys(q.Values))
	if create {
		keys = strings.Split(fields, ",")[3:11]
		target = resource{Available: base.Available, Props: map[string]Property{}}
	}
	r := Report{Code: "preview"}
	next := maps.Clone(target.Props)
	for _, k := range keys {
		v := q.Values[k]
		old := target.Props[k]
		p := Property{k, v, "local", ""}
		if v == "" || v == "inherit" {
			if k == "quota" || k == "reservation" {
				p = Property{k, "0", "default", ""}
			} else {
				p = inherit(base.Props[k], parent, q.Name)
			}
		}
		if p.Value == "" || p.Source != "default" && p.Source != "inherited" && p.Source != "local" {
			return reject
		}
		if old.Source == "received" {
			return reject
		}
		if !create && old == p {
			continue
		}
		next[k] = p
		// 只沿实际继承链向下传播，本地值即使相同也截断。
		affected := map[string]Property{q.Name: p}
		for _, name := range slices.Sorted(maps.Keys(s.Tree)) {
			if !strings.HasPrefix(name, q.Name+"/") || k == "quota" || k == "reservation" {
				continue
			}
			d := s.Tree[name]
			a, ok := affected[path.Dir(name)]
			if !ok {
				continue
			}
			prop, ok := d.Props[k]
			if !ok || prop.Source == "local" || prop.Source == "received" {
				continue
			}
			if prop.Source != "default" && prop.Source != "inherited" {
				return reject
			}
			affected[name] = inherit(a, path.Dir(name), name)
		}
		for _, name := range slices.Sorted(maps.Keys(affected)) {
			d := s.Tree[name]
			before := d.Props[k]
			after := affected[name]
			if before == after {
				continue
			}
			if d.Kind == "volume" || d.Kind != "" && (!d.private() || d.Mounted != "no" && (k == "mountpoint" || k == "readonly" || k == "atime")) {
				return reject
			}
			if k == "mountpoint" && (after.Value != "none" && !mountPath.MatchString(after.Value) || v == "inherit" && after.Value != "none" && d.Canmount == "on") {
				return reject
			}
			if k == "sync" && (after.Value == "disabled" || before.Value == "always" && after.Value != "always") {
				r.Risk = true
			}
			i := Impact{Name: name, After: after}
			if !create {
				i.Before = &before
			}
			r.Changes = append(r.Changes, i)
		}
	}

	if len(r.Changes) == 0 {
		return Report{Code: "unchanged"}
	}
	quota, res := number(next["quota"].Value), number(next["reservation"].Value)
	old := number(target.Props["reservation"].Value)
	if quota != 0 && quota < max(res, target.Used, number(target.RefReservation)) || res > max(old, target.Used) && res-max(old, target.Used) > base.Available {
		return Report{Code: "capacity"}
	}
	return r
}
func fingerprint(v any) string {
	b, _ := json.Marshal(v)
	return fmt.Sprintf("%x", sha256.Sum256(b))
}
func (q Change) run(ctx context.Context, owner string, read func() (treeState, error), mounts func(treeState, Report) string, execute func([]string) error) Report {
	if !q.Valid() || !version.MatchString(owner) {
		return Report{Code: "unsafe"}
	}
	s, err := read()
	if err != nil {
		return Report{Code: "unsafe"}
	}
	draft := q
	draft.Version = ""
	draft.Confirmed = false
	basis := Baseline{s.Identity, fingerprint(s.Tree[q.Name]), fingerprint(s.Tree[path.Dir(q.Name)]), fingerprint(s.Tree)}
	r := q.plan(s)
	if r.Code != "preview" {
		if q.Confirmed && r.Code != "capacity" {
			return Report{Code: "changed", Baseline: basis}
		}
		return r
	}
	dirs := mounts(s, r)
	if dirs == "" {
		return Report{Code: "mount"}
	}
	id := fingerprint([]any{owner, draft, basis, dirs})
	if q.Confirmed && q.Version != id {
		return Report{Code: "changed", Baseline: basis}
	}
	if encoded, _ := json.Marshal(r); len(encoded) > 90<<10 {
		return Report{Code: "unsafe"}
	}
	if !q.Confirmed {
		r.Version = id
		r.Baseline = basis
		return r
	}
	if ctx.Err() != nil {
		return Report{Code: "unavailable"}
	}
	// 同值的本地设置不参与执行，避免无变化的挂载属性触发副作用。
	if q.Action == "edit" {
		draft.Values = map[string]string{}
		for _, i := range r.Changes {
			if i.Name == q.Name {
				draft.Values[i.After.Name] = q.Values[i.After.Name]
			}
		}
	}
	err = execute(draft.args())
	now, e := read()
	r.Code = "unknown"
	if e != nil || now.Identity != s.Identity || ctx.Err() != nil {
		return r
	}
	for name, d := range s.Tree {
		if now.Tree[name].GUID != d.GUID || now.Tree[name].Kind != d.Kind {
			return r
		}
	}
	expected := len(s.Tree)
	if q.Action == "create" {
		expected++
	}
	if len(now.Tree) != expected || q.Action == "create" && (err != nil || now.Tree[q.Name].Kind != "filesystem") {
		return r
	}
	count := 0
	for j := range r.Changes {
		i := &r.Changes[j]
		d := now.Tree[i.Name]
		p, ok := d.Props[i.After.Name]
		if !ok {
			return r
		}
		i.Actual = &p
		i.Matched = p == i.After && (d.Mounted == s.Tree[i.Name].Mounted || q.Action == "create" && d.Mounted == "no")
		if i.Matched {
			count++
		}
	}
	switch {
	case count == len(r.Changes) && err == nil:
		r.Code = "ok"
	case count == 0:
		r.Code = "failed"
	case count < len(r.Changes):
		r.Code = "partial"
	}
	return r
}
