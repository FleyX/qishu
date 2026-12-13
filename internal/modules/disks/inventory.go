package disks

import (
	"bufio"
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Inventory struct {
	Mode    string `json:"mode"`
	Partial bool   `json:"partial"`
	Items   []Disk `json:"items"`
}
type Disk struct {
	Sequence    string  `json:"-"`
	Health      *Health `json:"health,omitempty"`
	Name        string  `json:"name"`
	Model       string  `json:"model,omitempty"`
	Capacity    *uint64 `json:"capacity,omitempty"`
	State       string  `json:"state"`
	Identity    string  `json:"identity,omitempty"`
	Fingerprint string  `json:"fingerprint,omitempty"`
	Nodes       []Node  `json:"nodes"`
}
type Node struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	Targets []string `json:"targets"`
	Mounts  *[]int   `json:"mounts,omitempty"`
}
type Reader func(context.Context, bool) (Inventory, error)

func New(mode string) Reader {
	return func(ctx context.Context, admin bool) (Inventory, error) {
		if mode == "mock" {
			d := Disk{Name: "sda", Model: "Demo", Capacity: new(uint64(1 << 40)), State: "online", Nodes: []Node{{"sda", "disk", []string{"sda1"}, &[]int{}}, {"sda1", "partition", []string{}, &[]int{42}}}}
			if admin {
				d.Identity = "known"
				d.Fingerprint = fingerprint("demo")
			}
			return Inventory{Mode: mode, Items: []Disk{d}}, nil
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		return scan(ctx, os.DirFS("/"), admin)
	}
}

// 只把明确支持的内核整盘名作为根，避免把无下游的虚拟设备当作物理容量。
var physical = regexp.MustCompile(`^((sd|vd|xvd)[a-z]+|nvme[0-9]+n[0-9]+|mmcblk[0-9]+)$`)
var deviceNumber = regexp.MustCompile(`^[0-9]+:[0-9]+$`)

func read(f fs.FS, path string) string {
	b, err := fs.ReadFile(f, path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func fingerprint(id string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(id))) }

func metadata(f fs.FS, base string, d *Disk, admin bool) {
	// 仅取驱动已缓存的属性，不发命令、不打开设备节点或进入挂载目录。
	model, id := "device/model", "device/wwid"
	switch {
	case strings.HasPrefix(d.Name, "nvme"):
		id = "wwid"
	case strings.HasPrefix(d.Name, "mmcblk"):
		model, id = "device/name", "device/cid"
	case !strings.HasPrefix(d.Name, "sd"):
		id = ""
	}
	d.Model = read(f, base+model)
	if n, err := strconv.ParseUint(read(f, base+"size"), 10, 55); err == nil {
		d.Capacity = new(n * 512)
		if n == 0 {
			d.State = "offline"
		} else {
			d.State = "online"
		}
	}
	switch read(f, base+"device/state") {
	case "offline", "blocked", "deleted", "dead", "deleting", "quiesce", "transport-offline", "suspended":
		d.State = "offline"
	case "running", "live":
	case "":
		if strings.HasPrefix(d.Name, "sd") || strings.HasPrefix(d.Name, "nvme") {
			d.State = "unknown"
		}
	default:
		d.State = "unknown"
	}
	if !admin {
		return
	}
	d.Identity = "missing"
	if id != "" {
		v := read(f, base+id)
		if v != "" && strings.Trim(strings.TrimPrefix(strings.TrimPrefix(v, "eui."), "naa."), "0.-") != "" {
			d.Identity = "known"
			d.Fingerprint = fingerprint(v)
		}
	}
}

type block struct {
	Node
	path, dev, seq string
}

func scan(ctx context.Context, f fs.FS, admin bool) (Inventory, error) {
	out := Inventory{Mode: "native", Items: []Disk{}}
	const root = "sys/block"
	entries, err := fs.ReadDir(f, root)
	if err != nil {
		return Inventory{}, err
	}
	blocks := map[string]*block{}
	add := func(name, kind, path, seq string) *block {
		b := &block{Node: Node{Name: name, Kind: kind, Targets: []string{}}, path: path, dev: read(f, path+"dev"), seq: seq}
		blocks[name] = b
		holders, e := fs.ReadDir(f, path+"holders")
		if e != nil {
			out.Partial = true
		}
		for _, h := range holders {
			b.Targets = append(b.Targets, h.Name())
		}
		return b
	}
	for _, entry := range entries {
		if ctx.Err() != nil {
			return Inventory{}, ctx.Err()
		}
		name := entry.Name()
		if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") || strings.HasPrefix(name, "zram") {
			continue
		}
		base := root + "/" + name + "/"
		seq := read(f, base+"diskseq")
		kind := "logical"
		if physical.MatchString(name) {
			kind = "disk"
			d := Disk{Sequence: seq, Name: name, State: "unknown", Nodes: []Node{}}
			metadata(f, base, &d, admin)
			if d.Capacity == nil || d.State == "unknown" {
				out.Partial = true
			}
			out.Items = append(out.Items, d)
		}
		b := add(name, kind, base, seq)
		children, e := fs.ReadDir(f, base[:len(base)-1])
		if e != nil {
			out.Partial = true
		}
		for _, child := range children {
			if !child.IsDir() || !strings.HasPrefix(child.Name(), name) {
				continue
			}
			path := base + child.Name() + "/"
			if read(f, path+"partition") == "" {
				out.Partial = true
				continue
			}
			add(child.Name(), "partition", path, seq)
			b.Targets = append(b.Targets, child.Name())
		}
	}
	mounts, complete := mountIDs(ctx, f)
	if !complete {
		out.Partial = true
	}
	// 挂载记录按设备号关联。热插拔复用名称或设备号时丢弃受影响的边。
	for name, b := range blocks {
		if ctx.Err() != nil {
			return Inventory{}, ctx.Err()
		}
		if b.instanceChanged(f) || b.dev != read(f, b.path+"dev") {
			delete(blocks, name)
			out.Partial = true
			continue
		}
		if !deviceNumber.MatchString(b.dev) {
			out.Partial = true
			continue
		}
		if ids := mounts[b.dev]; len(ids) > 0 || complete {
			b.Mounts = new(append([]int{}, ids...))
		}
	}
	counts := map[string]int{}
	for _, d := range out.Items {
		counts[d.Fingerprint]++
	}
	for i := range out.Items {
		d := &out.Items[i]
		if blocks[d.Name] == nil {
			*d = Disk{Name: d.Name, State: "changed", Nodes: []Node{}}
			if admin {
				d.Identity = "changed"
			}
			continue
		}
		if d.Fingerprint != "" && counts[d.Fingerprint] > 1 {
			d.Identity = "conflict"
			d.Fingerprint = ""
		}
		// 逐盘遍历共享的上层设备，保留汇合处所有边，每个节点只展示一次。
		queue := []string{d.Name}
		seen := map[string]bool{d.Name: true}
		for len(queue) > 0 {
			b := blocks[queue[0]]
			queue = queue[1:]
			n := b.Node
			n.Targets = []string{}
			for _, target := range b.Targets {
				if blocks[target] == nil {
					out.Partial = true
					continue
				}
				n.Targets = append(n.Targets, target)
				if !seen[target] {
					seen[target] = true
					queue = append(queue, target)
				}
			}
			d.Nodes = append(d.Nodes, n)
		}
	}
	return out, ctx.Err()
}

func (b *block) instanceChanged(f fs.FS) bool {
	path := b.path
	if b.Kind == "partition" {
		path = strings.TrimSuffix(path, b.Name+"/")
	}
	seq, err := strconv.ParseUint(b.seq, 10, 64)
	return err != nil || seq == 0 || read(f, path+"diskseq") != b.seq
}

func mountIDs(ctx context.Context, f fs.FS) (map[string][]int, bool) {
	ids := map[string][]int{}
	file, err := f.Open("proc/self/mountinfo")
	if err != nil {
		return ids, false
	}
	defer file.Close()
	s := bufio.NewScanner(file)
	complete, anyLine := true, false
	for s.Scan() {
		if ctx.Err() != nil {
			return ids, false
		}
		fields := strings.Fields(s.Text())
		if len(fields) < 10 || !deviceNumber.MatchString(fields[2]) || !strings.Contains(s.Text(), " - ") {
			complete = false
			continue
		}
		id, err := strconv.Atoi(fields[0])
		if err != nil || id <= 0 {
			complete = false
			continue
		}
		ids[fields[2]] = append(ids[fields[2]], id)
		anyLine = true
	}
	return ids, complete && anyLine && s.Err() == nil
}
