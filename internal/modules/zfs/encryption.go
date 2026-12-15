package zfs

import (
	"context"
	"path"
	"slices"
	"strings"
	"unicode/utf8"
)

type KeyChange struct {
	Mode      string `json:"mode"`
	Name      string `json:"name"`
	AllowWake bool   `json:"allowWake"`
	Ticket    string `json:"ticket"`
	Confirmed bool   `json:"confirmed"`
}
type KeyReport struct {
	Code   string `json:"code"`
	Ticket string `json:"ticket,omitempty"`
	PoolID string `json:"poolId,omitempty"`
	ID     string `json:"id,omitempty"`
	Root   string `json:"root,omitempty"`
	State  string `json:"state,omitempty"`
}

func (q KeyChange) Valid(secret string) bool {
	pool, _, child := strings.Cut(q.Name, "/")
	if !q.AllowWake || len(q.Name) > 255 || !poolName.MatchString(pool) || child && !changeName.MatchString(q.Name) {
		return false
	}
	switch q.Mode {
	case "status":
		return !q.Confirmed && q.Ticket == "" && secret == ""
	case "create":
		if !child {
			return false
		}
	case "load", "unload", "change":
	default:
		return false
	}
	if !q.Confirmed {
		return q.Ticket == "" && secret == ""
	}
	if !version.MatchString(q.Ticket) {
		return false
	}
	if q.Mode == "unload" {
		return secret == ""
	}
	return len(secret) >= 8 && len(secret) <= 512 && utf8.ValidString(secret) && !strings.ContainsAny(secret, "\x00\r\n")
}

type keyView struct {
	report             KeyReport
	inventory, binding string
	managed, parent    bool
}

func parseKeys(q KeyChange, p TransferPool, raw string) (keyView, bool) {
	v := keyView{report: KeyReport{PoolID: p.ID, State: "absent"}, inventory: fingerprint(raw)}
	seen := map[string]bool{}
	for line := range strings.SplitSeq(raw, "\n") {
		a := strings.Split(line, "\t")
		if len(a) != 7 || !inside(a[0], p.Name) || seen[a[0]] || !guid(a[1]) {
			return keyView{}, false
		}
		seen[a[0]] = true
		if a[0] == q.boundName() {
			v.binding = fingerprint(line)
		}
		if a[0] == path.Dir(q.Name) {
			v.parent = true
		}
		if a[0] != q.Name {
			continue
		}
		v.report.ID = a[1]
		if a[2] == "off" && a[3] == "-" && a[4] == "-" {
			v.report.State = "off"
			continue
		}
		if !inside(a[3], p.Name) || !datasetName.MatchString(a[3]) || a[4] != "available" && a[4] != "unavailable" {
			return keyView{}, false
		}
		v.report.Root = a[3]
		v.report.State = a[4]
		v.managed = a[3] == q.Name && a[5] == "passphrase" && a[6] == "prompt"
	}
	return v, seen[p.Name]
}
func (v keyView) permits(mode string) bool {
	switch mode {
	case "create":
		return v.parent && v.report.State == "absent"
	case "load":
		return v.managed && v.report.State == "unavailable"
	case "change", "unload":
		return v.managed && v.report.State == "available"
	}
	return false
}

const keyFields = "name,guid,encryption,encryptionroot,keystatus,keyformat,keylocation"

func (q KeyChange) boundName() string {
	if q.Mode == "create" {
		return path.Dir(q.Name)
	}
	return q.Name
}

// 创建由原生排他语义拒绝同名对象。核准后只按名复查父级或现有目标，不递归枚举。
func (q KeyChange) stillCurrent(ctx context.Context, b keyProof) bool {
	p := b.pool
	t, e := readTopology(ctx, p.Name)
	if e != nil || t.pool.GUID != p.ID || t.identity() != b.topology || !propertiesForTransfer(ctx, &p) || p.Readonly != "off" || p.Cache != b.pool.Cache {
		return false
	}
	raw, e := deleteCommand(ctx, zfsTool, "", "list", "-Hp", "-t", "filesystem", "-o", keyFields, q.boundName())
	return e == nil && fingerprint(raw) == b.view.binding
}

func keyState(ctx context.Context, q KeyChange, p TransferPool) (keyView, bool) {
	raw, e := deleteCommand(ctx, zfsTool, "", "list", "-Hpr", "-t", "filesystem", "-o", keyFields, p.Name)
	if e != nil || !propertiesForTransfer(ctx, &p) {
		return keyView{}, false
	}
	return parseKeys(q, p, raw)
}
func (q KeyChange) args() []string {
	switch q.Mode {
	case "create":
		return []string{"create", "-u", "-o", "encryption=aes-256-gcm", "-o", "keyformat=passphrase", "-o", "keylocation=prompt", q.Name}
	case "change":
		return []string{"change-key", "-o", "keyformat=passphrase", "-o", "keylocation=prompt", q.Name}
	case "load":
		return []string{"load-key", "-L", "prompt", q.Name}
	case "unload":
		return []string{"unload-key", q.Name}
	}
	return nil
}

type keyProof struct {
	pool               TransferPool
	devices            transferProof
	view               keyView
	revision, topology string
}

func inspectKeys(ctx context.Context, q KeyChange) (keyProof, string) {
	var b keyProof
	pool, _, _ := strings.Cut(q.Name, "/")
	t, e := readTopology(ctx, pool)
	if e != nil {
		return b, "unavailable"
	}
	p := TransferPool{Name: pool, ID: t.pool.GUID, Active: true}
	for _, n := range t.nodes {
		if n.Kind == "disk" {
			p.Members = append(p.Members, n.Name)
		}
	}
	slices.Sort(p.Members)
	if !propertiesForTransfer(ctx, &p) || p.Readonly != "off" {
		return b, "blocked"
	}
	b.pool = p
	b.topology = t.identity()
	var code string
	b.devices, code = inspectTransfer(ctx, p, t.identity())
	if code != "" {
		return b, code
	}
	deps, code := transferDependencies(ctx, p)
	if code != "" {
		return b, code
	}
	v, ok := keyState(ctx, q, p)
	if !ok {
		return b, "unavailable"
	}
	b.view = v
	b.revision = fingerprint([]string{q.Mode, q.Name, b.devices.revision, deps, v.inventory})
	return b, ""
}

func ManageKeys(ctx context.Context, q KeyChange, secret string, approve func(context.Context) func() bool) KeyReport {
	if !q.Valid(secret) {
		return KeyReport{Code: "blocked"}
	}
	if q.Mode == "status" {
		pool, _, _ := strings.Cut(q.Name, "/")
		t, e := readTopology(ctx, pool)
		if e != nil {
			return KeyReport{Code: "unavailable"}
		}
		v, ok := keyState(ctx, q, TransferPool{Name: pool, ID: t.pool.GUID})
		if !ok {
			return KeyReport{Code: "unavailable"}
		}
		v.report.Code = "checked"
		return v.report
	}
	return q.runKey(ctx, secret, approve, func() (keyProof, string) { return inspectKeys(ctx, q) }, func(b keyProof) bool { return q.stillCurrent(ctx, b) }, func(input string, args ...string) bool {
		_, err := deleteCommand(ctx, zfsTool, input, args...)
		return err == nil
	})
}

func (q KeyChange) runKey(ctx context.Context, secret string, approve func(context.Context) func() bool, inspect func() (keyProof, string), sameTarget func(keyProof) bool, execute func(string, ...string) bool) KeyReport {
	b, code := inspect()
	if code != "" {
		return KeyReport{Code: code}
	}
	r := b.view.report
	if !q.Confirmed {
		if !b.view.permits(q.Mode) {
			r.Code = "unsupported"
			return r
		}
		r.Code = "preview"
		r.Ticket = b.revision
		return r
	}
	changed := KeyReport{Code: "changed"}
	if !b.view.permits(q.Mode) || q.Ticket != b.revision || approve == nil || ctx.Err() != nil || len(b.devices.members) == 0 {
		return changed
	}
	// 全部设备和依赖慢扫描在挑战之前。核准后只复核成员实例、池身份和数据集属性。
	valid := approve(ctx)
	if valid == nil || !valid() {
		return changed
	}
	for _, same := range b.devices.members {
		if !same() {
			return changed
		}
	}
	if !sameTarget(b) || ctx.Err() != nil || !valid() {
		return changed
	}
	input := ""
	if secret != "" {
		input = secret + "\n"
	}
	success := execute(input, q.args()...)
	// 即使命令失败也要复读。已加载不能证明新口令生效，另做一次只读验证。
	after, code := inspect()
	unknown := KeyReport{Code: "unknown"}
	if code != "" || after.pool.ID != b.pool.ID || after.devices.revision != b.devices.revision || ctx.Err() != nil {
		return unknown
	}
	actual := after.view.report
	actual.Code = "unknown"
	expected := "available"
	if q.Mode == "unload" {
		expected = "unavailable"
	}
	if !success || !after.view.managed || actual.State != expected || actual.ID == "" || q.Mode != "create" && actual.ID != r.ID {
		return actual
	}
	if (q.Mode == "create" || q.Mode == "change") && !execute(input, "load-key", "-n", "-L", "prompt", q.Name) {
		return actual
	}
	if ctx.Err() == nil {
		actual.Code = "complete"
	}
	return actual
}
