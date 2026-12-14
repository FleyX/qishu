package shares

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const historyLimit = 20

type Version struct {
	ID string `json:"id"`
	At int64  `json:"at"`
}

type record struct {
	Version
	name  string
	saved file
}

type archive struct {
	dir, parent string
	entries     []record
}

var versionFile = regexp.MustCompile(`^([0-9]{12})-([0-9]{13})-([0-9a-f]{64})$`)

func versionName(number, at int64, data string) string {
	prefix := fmt.Sprintf("%012d-%013d", number, at)
	return fmt.Sprintf("%s-%x", prefix, sha256.Sum256([]byte(prefix+"\n"+data)))
}

// 只读取固定私有目录中的连续版本。未识别内容、裁剪中断和不安全的元数据均阻断写入。
func (h host) history(path string) (archive, bool) {
	a := archive{dir: path + ".history"}
	info, err := h.safe(a.dir, true)
	if os.IsNotExist(err) {
		return a, true
	}
	if err != nil || info.Mode().Perm() != 0700 {
		return a, false
	}
	a.parent, err = h.directory(a.dir)
	if err != nil {
		return a, false
	}
	d, err := os.Open(a.dir)
	if err != nil {
		return a, false
	}
	defer d.Close()
	names, err := d.Readdirnames(historyLimit)
	if err != nil || len(names) >= historyLimit {
		return a, false
	}
	slices.Sort(names)
	for _, name := range names {
		fields := versionFile.FindStringSubmatch(name)
		if fields == nil {
			return a, false
		}
		n, _ := strconv.ParseInt(fields[1], 10, 64)
		at, _ := strconv.ParseInt(fields[2], 10, 64)
		f, e := h.read(filepath.Join(a.dir, name))
		if e != nil || f.Mode != 0600 || f.Gid != h.uid || n <= 0 || len(a.entries) > 0 && n != a.next() || name != versionName(n, at, f.Data) {
			return a, false
		}
		a.entries = append(a.entries, record{Version{strconv.FormatInt(n, 10), at}, name, f})
	}
	return a, true
}

func (a archive) next() int64 {
	if len(a.entries) == 0 {
		return 1
	}
	n, _ := strconv.ParseInt(a.entries[len(a.entries)-1].ID, 10, 64)
	return n + 1
}
func (a archive) list() Result {
	r := Result{Code: "preview", Versions: []Version{}}
	for _, v := range slices.Backward(a.entries) {
		r.Versions = append(r.Versions, v.Version)
	}
	return r
}

func (a archive) selected(id string) file {
	for _, v := range a.entries {
		if v.ID == id {
			return v.saved
		}
	}
	return file{}
}
func (a archive) revision() [32]byte { return sha256.Sum256([]byte(fmt.Sprintf("%#v", a))) }
func (h host) unchanged(path string, a archive) bool {
	b, ok := h.history(path)
	return ok && b.revision() == a.revision()
}

// 当前文件算一个版本。仅在核实新授权后归档旧配置，失败保留 .previous 供人工复核。
func (h host) savePrevious(path string, a archive, old file) bool {
	if !h.unchanged(path, a) || a.next() > 999999999999 {
		return false
	}
	if a.parent == "" && os.Mkdir(a.dir, 0700) != nil {
		return false
	}
	parent, err := h.directory(a.dir)
	if err != nil || a.parent != "" && parent != a.parent {
		return false
	}
	name := versionName(a.next(), time.Now().UnixMilli(), old.Data)
	if _, ok := h.create(filepath.Join(a.dir, name), old.Data, 0600); !ok {
		return false
	}
	if len(a.entries) == historyLimit-1 {
		first := a.entries[0]
		if !h.remove(filepath.Join(a.dir, first.name), first.saved) {
			return false
		}
	}
	dir, err := os.Open(a.dir)
	if err != nil {
		return false
	}
	defer dir.Close()
	return dir.Sync() == nil
}

var versionID = regexp.MustCompile(`^[1-9][0-9]{0,11}$`)

func (q Request) restore() bool { return q.Action == "smbRestore" || q.Action == "nfsRestore" }
func (q Request) validHistory() bool {
	if q.Share != nil || q.Export != nil {
		return false
	}
	if !q.restore() {
		return (q.Action == "smbHistory" || q.Action == "nfsHistory") && q.Version == "" && !q.Confirmed && q.Ticket == "" && q.ConfirmTarget == ""
	}
	return versionID.MatchString(q.Version) && (!q.Confirmed && q.Ticket == "" && q.ConfirmTarget == "" || q.Confirmed && digest.MatchString(q.Ticket) && q.ConfirmTarget == q.Version)
}

func (q Request) permitted(path string) bool {
	p := q.Private
	return p == "" || p != "/" && !strings.HasPrefix(path+"/", p+"/") && !strings.HasPrefix(p+"/", path+"/")
}

// 比较仅使用受管条目，不回传主配置、外部授权或本机命令输出。
func difference(before, after map[string]string) Result {
	var keys []string
	for k, v := range before {
		if after[k] != v {
			keys = append(keys, k)
		}
	}
	for k := range after {
		if _, ok := before[k]; !ok {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	var r Result
	r.Code = "preview"
	for _, k := range keys {
		r.Before += before[k]
		r.After += after[k]
	}
	return r
}

func smbBlocks(list []Share) map[string]string {
	blocks := map[string]string{}
	for _, s := range list {
		var b strings.Builder
		fmt.Fprintf(&b, "[%s]\n", s.Name)
		for _, kv := range s.options() {
			fmt.Fprintf(&b, "%s = %s\n", kv[0], kv[1])
		}
		blocks[s.Name] = b.String()
	}
	return blocks
}
func exportBlocks(list []Export) map[string]string {
	blocks := map[string]string{}
	for _, x := range list {
		var b strings.Builder
		fmt.Fprintln(&b, x.Path)
		for _, c := range x.Clients {
			fmt.Fprintf(&b, "  %s(%s)\n", c.Address, c.options())
		}
		blocks[x.Path] = b.String()
	}
	return blocks
}
