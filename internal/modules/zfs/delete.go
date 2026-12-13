package zfs

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"qishu/internal/modules/disks"
	"sort"
	"strconv"
	"strings"
)

type DeleteRequest struct {
	Review      map[string]string `json:"review,omitempty"`
	PoolID      string            `json:"poolId,omitempty"`
	Name        string            `json:"name"`
	Recursive   bool              `json:"recursive"`
	Version     string            `json:"version,omitempty"`
	Confirmed   bool              `json:"confirmed,omitempty"`
	ConfirmName string            `json:"confirmName,omitempty"`
}

func (q DeleteRequest) Valid() bool {
	if len(q.Name) > 255 || !datasetName.MatchString(q.Name) || !strings.Contains(q.Name, "/") {
		return false
	}
	for _, part := range strings.Split(q.Name, "/") {
		if strings.TrimSpace(part) != part || part == "." || part == ".." {
			return false
		}
	}
	if q.Review != nil || q.PoolID != "" {
		if q.Confirmed || q.Version != "" || q.ConfirmName != "" || len(q.PoolID) != 64 || strings.Trim(q.PoolID, "0123456789abcdef") != "" || q.Review[q.Name] == "" {
			return false
		}
		for name, id := range q.Review {
			if !inside(name, q.Name) || !q.Recursive && name != q.Name || !deleteNumber(id) || id == "0" || len(name) > 255 {
				return false
			}
		}
		return true
	}
	if !q.Confirmed {
		return q.Version == "" && q.ConfirmName == ""
	}
	return q.ConfirmName == q.Name && len(q.Version) == 64 && strings.Trim(q.Version, "0123456789abcdef") == ""
}

type DeleteItem struct {
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Used   string `json:"used"`
	Origin string `json:"origin"`
	Clones string `json:"clones"`
	State  string `json:"state"`
}
type DeleteResult struct {
	PoolID  string       `json:"poolId,omitempty"`
	Code    string       `json:"code"`
	Version string       `json:"version,omitempty"`
	Items   []DeleteItem `json:"items,omitempty"`
}
type deletion struct {
	DeleteResult
	root string
	rows map[string][]string
}

func deleteCommand(ctx context.Context, tool, input string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin"}
	cmd.Stdin = strings.NewReader(input)
	var out limitedOutput
	cmd.Stdout = &out
	err := cmd.Run()
	return strings.TrimSuffix(out.buf.String(), "\n"), err
}
func deleteBinding(p Pool, devices, raw string) (string, error) {
	if devices == "" || p.State != "ONLINE" || p.Scan == nil || p.Scan.GUID == "" || p.guid != p.Scan.GUID || p.Scan.Revision == "" {
		return "", invalid
	}
	values := map[string]string{}
	for line := range strings.SplitSeq(raw, "\n") {
		k, v, ok := strings.Cut(line, "\t")
		if !ok || v == "" || values[k] != "" {
			return "", invalid
		}
		values[k] = v
	}
	if len(values) != 4 || values["guid"] != p.Scan.GUID || values["bootfs"] != "-" || values["readonly"] != "off" || values["altroot"] != "-" {
		return "", invalid
	}
	h := sha256.New()
	fmt.Fprintf(h, "%q %q %q %q", p.Name, p.Scan.Revision, devices, raw)
	seen := map[string]bool{}
	for _, n := range p.Nodes {
		id, err := strconv.ParseUint(n.guid, 10, 64)
		if n.State != "ONLINE" || err != nil || id == 0 || strconv.FormatUint(id, 10) != n.guid || seen[n.guid] || n.Kind == "root" && n.guid != p.guid {
			return "", invalid
		}
		seen[n.guid] = true
		fmt.Fprintf(h, "%q %q %q %q %q", n.Position, n.Kind, n.Disk, n.State, n.guid)
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}
func deletePool(ctx context.Context, pool string) (binding, guid string, err error) {
	return guardedPool(ctx, pool, false)
}
func guardedPool(ctx context.Context, pool string, wake bool) (binding, guid string, err error) {
	inv, err := New("native")(ctx)
	if err != nil || !inv.Available {
		return "", "", invalid
	}
	for _, p := range inv.Items {
		if p.Name != pool || !checkedPool(p, os.ReadFile, wake) {
			continue
		}
		members := map[string]bool{}
		for _, n := range p.Nodes {
			if n.Kind == "disk" {
				members[n.Disk] = true
			}
		}
		devices := disks.DeleteDeviceEvidence(ctx, members)
		if devices == "" {
			break
		}
		raw, err := deleteCommand(ctx, "/usr/sbin/zpool", "", "get", "-Hp", "-o", "property,value", "guid,bootfs,readonly,altroot", pool)
		if err != nil {
			break
		}
		id, err := deleteBinding(p, devices, raw)
		if err != nil {
			break
		}
		return id, p.Scan.GUID, nil
	}
	return "", "", invalid
}
func inspectDelete(ctx context.Context, q DeleteRequest) (deletion, error) {
	pool, _, _ := strings.Cut(q.Name, "/")
	binding, guid, err := deletePool(ctx, pool)
	if err != nil {
		return deletion{}, err
	}
	raw, err := deleteCommand(ctx, zfsTool, "", "list", "-Hpr", "-t", "all", "-o", "name,type,guid,used,mounted,volmode,userrefs,defer_destroy,clones,origin,mountpoint,canmount,readonly,sharenfs,sharesmb,compression,quota,reservation,recordsize,atime,sync,volsize,receive_resume_token,createtxg", pool)
	if err != nil {
		return deletion{}, err
	}
	d, err := parseDelete(q, raw, binding)
	if err == nil && d.Code == "preview" {
		for _, item := range d.Items {
			if item.Kind == "volume" {
				if _, statErr := os.Lstat("/dev/zvol/" + item.Name); !os.IsNotExist(statErr) {
					return deletion{}, invalid
				}
			}
		}
	}

	after, again, e := deletePool(ctx, pool)
	if err != nil || e != nil || after != binding || again != guid {
		return deletion{}, invalid
	}
	d.PoolID = fmt.Sprintf("%x", sha256.Sum256([]byte(guid+":"+d.root)))
	return d, nil
}
func inside(name, target string) bool {
	return name == target || strings.HasPrefix(name, target+"/") || strings.HasPrefix(name, target+"@") || strings.HasPrefix(name, target+"#")
}
func deleteNumber(v string) bool { _, e := strconv.ParseUint(v, 10, 64); return e == nil }
func parseDelete(q DeleteRequest, raw, binding string) (deletion, error) {
	d := deletion{DeleteResult: DeleteResult{Code: "preview", Items: []DeleteItem{}}, rows: map[string][]string{}}
	pool, _, _ := strings.Cut(q.Name, "/")
	var names []string
	for line := range strings.SplitSeq(raw, "\n") {
		a := strings.Split(line, "\t")
		if len(a) != 24 || !inside(a[0], pool) || d.rows[a[0]] != nil || !deleteNumber(a[2]) || a[2] == "0" {
			return deletion{}, invalid
		}
		d.rows[a[0]] = a
		if inside(a[0], q.Name) {
			names = append(names, a[0])
		}
	}
	if d.rows[pool] == nil || d.rows[pool][1] != "filesystem" {
		return deletion{}, invalid
	}
	d.root = d.rows[pool][2]
	d.PoolID = fmt.Sprintf("%x", sha256.Sum256([]byte(d.root)))
	if d.rows[q.Name] == nil && len(names) > 0 {
		return deletion{}, invalid
	}
	if d.rows[q.Name] == nil {
		d.Code = "missing"
		return d, nil
	}
	sort.Strings(names)
	h := sha256.New()
	fmt.Fprintf(h, "%q %q %t %q", binding, q.Name, q.Recursive, d.root)
	for _, name := range names {
		a := d.rows[name]
		fmt.Fprintf(h, "%q", a)
		item := DeleteItem{name, a[1], a[2], a[3], a[9], a[8], "ready"}
		switch a[1] {
		case "filesystem", "volume":
			if d.rows[name[:strings.LastIndexByte(name, '/')]] == nil || !datasetName.MatchString(name) || !deleteNumber(a[3]) || !deleteNumber(a[23]) {
				return deletion{}, invalid
			}
			mountedOrShared := a[1] == "filesystem" && (a[4] != "no" || a[13] != "off" || a[14] != "off")
			exposed := a[1] == "volume" && a[5] != "none"
			if a[22] != "-" || mountedOrShared || exposed {
				item.State = "busy"
			}
			// 删除最后一个克隆可能同时销毁延迟删除的树外来源。
			if a[9] != "-" && (!inside(a[9], q.Name) || d.rows[a[9]] == nil) {
				item.State = "external"
			}
		case "snapshot":
			parent, snap, ok := strings.Cut(name, "@")
			if !ok || !propertyValue.MatchString(snap) || d.rows[parent] == nil || !deleteNumber(a[3]) {
				return deletion{}, invalid
			}
			if a[6] != "0" || a[7] != "off" {
				item.State = "held"
			}
			if a[8] != "-" {
				for _, clone := range strings.Split(a[8], ",") {
					if !inside(clone, q.Name) || d.rows[clone] == nil || d.rows[clone][9] != name {
						item.State = "external"
					}
				}
			}
		default:
			item.State = "unsupported"
		}
		if !q.Recursive && name != q.Name {
			item.State = "outside"
		}
		if item.State != "ready" {
			d.Code = "blocked"
		}
		d.Items = append(d.Items, item)
	}
	if d.Code == "preview" {
		d.Version = fmt.Sprintf("%x", h.Sum(nil))
	}
	return d, nil
}

// 固定程序在池内同一同步上下文先检查全部身份和边，再按依赖顺序逐项销毁。
// 名称只作为 argv 传递。任何检查失败都不扩大范围或重试。
const destroyProgram = `
local args = ...
local expected, seen, order = {}, {}, {}
assert(tostring(zfs.get_prop(args.argv[1],"guid"))==args.argv[2])
for i=3,#args.argv,2 do
 local n=args.argv[i]
 assert(tostring(zfs.get_prop(n,"guid"))==args.argv[i+1])
 expected[n]=true
end
local function visit(n)
 assert(expected[n])
 if seen[n] then return end
 seen[n]=true
 if string.find(n,"@",1,true) then
   assert(zfs.get_prop(n,"userrefs")==0 and zfs.get_prop(n,"defer_destroy")=="off")
   for c in zfs.list.clones(n) do visit(c) end
 else
   local origin=zfs.get_prop(n,"origin")
   assert(not origin or expected[origin])
   if zfs.get_prop(n,"type")=="volume" then assert(zfs.get_prop(n,"volmode")=="none") end
   for b in zfs.list.bookmarks(n) do error("bookmark") end
   for c in zfs.list.children(n) do visit(c) end
   for s in zfs.list.snapshots(n) do visit(s) end
 end
 order[#order+1]=n
end
visit(args.argv[3])
assert(#order*2+2==#args.argv)
for _,n in ipairs(order) do assert(zfs.sync.destroy(n)==0) end
`

func destroy(ctx context.Context, q DeleteRequest, d deletion) {
	pool, _, _ := strings.Cut(q.Name, "/")
	root, _ := strconv.ParseUint(d.root, 10, 64)
	args := []string{"program", "--", pool, "-", pool, strconv.FormatInt(int64(root), 10)}
	for _, item := range d.Items {
		id, _ := strconv.ParseUint(item.ID, 10, 64)
		args = append(args, item.Name, strconv.FormatInt(int64(id), 10))
	}
	// 命令退出码无法证明逐项结果，统一重新读取。
	_, _ = deleteCommand(ctx, zfsTool, destroyProgram, args...)
}

// 核对清单只能证明原确认范围，默认逐项未知，只有原生回读才能改变状态。
func (q DeleteRequest) ReviewItems() []DeleteItem {
	items := make([]DeleteItem, 0, len(q.Review))
	for name, id := range q.Review {
		items = append(items, DeleteItem{Name: name, ID: id, State: "unknown"})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items
}
func runDelete(ctx context.Context, q DeleteRequest, read func(context.Context, DeleteRequest) (deletion, error), apply func(context.Context, DeleteRequest, deletion)) DeleteResult {
	if !q.Valid() {
		return DeleteResult{Code: "invalid"}
	}
	d, err := read(ctx, q)
	if err != nil {
		return DeleteResult{Code: "unavailable"}
	}
	if q.Review != nil {
		prior := deletion{DeleteResult: DeleteResult{PoolID: q.PoolID, Items: q.ReviewItems()}}
		return reconcileDelete(prior, d, nil)
	}
	if !fitsDeleteFrame(d.DeleteResult) {
		return DeleteResult{Code: "tooLarge"}
	}
	if !q.Confirmed {
		return d.DeleteResult
	}
	if d.Code != "preview" || d.Version != q.Version || ctx.Err() != nil {
		d.Code = "changed"
		d.Version = ""
		return d.DeleteResult
	}
	apply(ctx, q, d)
	after, err := read(ctx, q)
	return reconcileDelete(d, after, err)
}
func reconcileDelete(d, after deletion, err error) DeleteResult {
	ids := map[string]bool{}
	for _, row := range after.rows {
		ids[row[2]] = true
	}
	d.Version = ""
	d.Code = "ok"
	for i, item := range d.Items {
		state := "unknown"
		if err == nil && d.PoolID != "" && d.PoolID == after.PoolID {
			if row := after.rows[item.Name]; row == nil {
				state = "deleted"
				if ids[item.ID] {
					state = "unknown"
				}
			} else if row[2] == item.ID {
				state = "present"
			}
		}
		d.Items[i].State = state
		if state == "unknown" {
			d.Code = "unknown"
		} else if state == "present" && d.Code == "ok" {
			d.Code = "incomplete"
		}
	}
	return d.DeleteResult
}
