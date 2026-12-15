package zfs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"time"

	"qishu/internal/modules/disks"
)

type Reader func(context.Context) (Inventory, error)
type Inventory struct {
	Mode      string `json:"mode"`
	Available bool   `json:"available"`
	Items     []Pool `json:"items"`
}
type Pool struct {
	guid      string
	Scan      *Scan   `json:"scan,omitempty"`
	Name      string  `json:"name"`
	State     string  `json:"state"`
	Capacity  *uint64 `json:"capacity,omitempty"`
	Allocated *uint64 `json:"allocated,omitempty"`
	Nodes     []Node  `json:"nodes"`
}
type Node struct {
	guid     string
	Position string  `json:"position"`
	Kind     string  `json:"kind"`
	State    string  `json:"state"`
	Disk     string  `json:"disk,omitempty"`
	Read     *uint64 `json:"read,omitempty"`
	Write    *uint64 `json:"write,omitempty"`
	Checksum *uint64 `json:"checksum,omitempty"`
}

type limitedOutput struct{ buf bytes.Buffer }

func (o *limitedOutput) Write(p []byte) (int, error) {
	if o.buf.Len()+len(p) > 8<<20 {
		return 0, errors.New("zpool output limit")
	}
	return o.buf.Write(p)
}

func New(mode string) Reader {
	gate := make(chan struct{}, 1)
	return func(ctx context.Context) (Inventory, error) {
		if mode == "mock" {
			zero := new(uint64)
			return Inventory{mode, true, []Pool{{"", nil, "demo", "ONLINE", new(uint64(1 << 40)), new(uint64(1 << 38)), []Node{
				{"", "data.0", "root", "ONLINE", "", zero, zero, zero}, {"", "data.0.0", "disk", "ONLINE", "sda", zero, zero, zero},
			}}}}, nil
		}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		select {
		case gate <- struct{}{}:
			defer func() { <-gate }()
		case <-ctx.Done():
			return Inventory{}, ctx.Err()
		}
		// 在模块未加载时不启动工具，避免触发模块加载。只查询已导入池的内核统计。
		const binary = "/usr/sbin/zpool"
		for _, path := range []string{binary, "/sys/module/zfs", "/dev/zfs"} {
			if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
				return Inventory{mode, false, []Pool{}}, nil
			} else if err != nil {
				return Inventory{}, err
			}
		}
		cmd := exec.CommandContext(ctx, binary, "status", "-j", "-p", "-P")
		cmd.Env = []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin"}
		var out limitedOutput
		cmd.Stdout = &out
		if err := cmd.Run(); err != nil {
			return Inventory{}, err
		}
		inv, err := parse(out.buf.Bytes(), resolver(ctx, disks.New(mode), os.Readlink))
		if err == nil {
			err = ctx.Err()
		}
		return inv, err
	}
}

var byID = regexp.MustCompile(`^(ata|scsi|wwn|nvme|virtio|usb)-[a-zA-Z0-9_.:+-]+$`)

func resolver(ctx context.Context, read disks.Reader, link func(string) (string, error)) func(string) string {
	var index map[string]string
	return func(id string) string {
		// 不能用历史 path 匹配同名新盘。只接受系统当前的稳定链接，清单复核前后必须一致。
		if !byID.MatchString(id) {
			return ""
		}
		path := "/dev/disk/by-id/" + id
		target, err := link(path)
		if err != nil {
			return ""
		}
		if index == nil {
			index = map[string]string{}
			inv, err := read(ctx, true)
			if err != nil {
				return ""
			}
			for _, d := range inv.Items {
				// 清单会在多个盘下重复列出共享逻辑设备。只沿整盘根节点的一层边匹配分区。
				direct := map[string]string{}
				for _, root := range d.Nodes {
					if root.Kind == "disk" && root.Name == d.Name {
						direct[root.Name] = "disk"
						for _, name := range root.Targets {
							direct[name] = "partition"
						}
					}
				}
				for _, n := range d.Nodes {
					if kind, ok := direct[n.Name]; !ok || kind != n.Kind {
						continue
					}
					key := "../../" + n.Name
					// 冲突一旦出现就保持未关联，不能由后续遍历覆盖。
					if _, seen := index[key]; seen || d.State != "online" || d.Identity != "known" {
						index[key] = ""
					} else {
						index[key] = d.Name
					}
				}
			}
		}
		if again, err := link(path); err == nil && again == target {
			return index[target]
		}
		return ""
	}
}

var invalid = errors.New("invalid zpool status")
var poolName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:-]*$`)

type record struct {
	Expansion json.RawMessage `json:"raidz_expand_stats"`
	Whole     json.RawMessage `json:"whole_disk"`
	Path      string          `json:"path"`
	Class     string          `json:"class"`
	Required  *uint64         `json:"rep_dev_size,string"`
	VdevGUID  string          `json:"guid"`
	GUID      string          `json:"pool_guid"`
	Stats     json.RawMessage `json:"scan_stats"`
	Config    string          `json:"txg"`

	Name     string
	State    string
	Kind     string  `json:"vdev_type"`
	ID       string  `json:"devid"`
	Total    *uint64 `json:"total_space,string"`
	Used     *uint64 `json:"alloc_space,string"`
	Read     *uint64 `json:"read_errors,string"`
	Write    *uint64 `json:"write_errors,string"`
	Checksum *uint64 `json:"checksum_errors,string"`
	Vdevs    json.RawMessage
	Logs     json.RawMessage
	Special  json.RawMessage
	Dedup    json.RawMessage
	L2cache  json.RawMessage
	Spares   json.RawMessage
}

// 对象键可能包含完整设备路径。只保留原生顺序，不用 map 排序或把键作为展示名称。
func each(raw json.RawMessage, visit func(int, record) error) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, e := d.Token(); e != nil || t != json.Delim('{') {
		return invalid
	}
	for i := 0; d.More(); i++ {
		if _, err := d.Token(); err != nil {
			return invalid
		}
		var v record
		if err := d.Decode(&v); err != nil || v.Name == "" {
			return invalid
		}
		if err := visit(i, v); err != nil {
			return err
		}
	}
	_, err := d.Token()
	return err
}

func state(s string) string {
	switch s {
	case "ONLINE", "CLOSED", "OFFLINE", "REMOVED", "CANT_OPEN", "FAULTED", "DEGRADED", "UNAVAIL", "AVAIL", "INUSE", "SUSPENDED":
		return s
	}
	return "UNKNOWN"
}

func parse(data []byte, resolve func(string) string) (Inventory, error) {
	out := Inventory{"native", true, []Pool{}}
	var doc struct{ Pools json.RawMessage }
	if json.Unmarshal(data, &doc) != nil {
		return Inventory{}, invalid
	}
	err := each(doc.Pools, func(_ int, v record) error {
		if !poolName.MatchString(v.Name) || v.State == "" {
			return invalid
		}
		p := Pool{guid: v.GUID, Scan: scan(v), Name: v.Name, State: state(v.State), Nodes: []Node{}}
		var walk func(json.RawMessage, string, int) error
		walk = func(raw json.RawMessage, parent string, depth int) error {
			if depth > 32 {
				return invalid
			}
			return each(raw, func(i int, r record) error {
				n := Node{guid: r.VdevGUID, Position: fmt.Sprintf("%s.%d", parent, i), State: state(r.State), Kind: "unknown", Read: r.Read, Write: r.Write, Checksum: r.Checksum}
				switch r.Kind {
				case "root", "mirror", "raidz", "draid", "replacing", "spare", "disk", "file", "missing", "dspare":
					n.Kind = r.Kind
				}
				if parent == "data" {
					if i != 0 || r.Name != p.Name {
						return invalid
					}
					n.Kind = "root"
					p.Capacity, p.Allocated = r.Total, r.Used
					// status 省略值为零的 alloc_space，仅在已取得在线根统计时还原零值。
					if r.Total != nil && r.Used == nil && n.State == "ONLINE" {
						p.Allocated = new(uint64)
					}
				}
				if n.Kind == "disk" && n.State == "ONLINE" && len(r.Vdevs) == 0 {
					n.Disk = resolve(r.ID)
				}
				p.Nodes = append(p.Nodes, n)
				if len(r.Vdevs) > 0 {
					return walk(r.Vdevs, n.Position, depth+1)
				}
				return nil
			})
		}
		for _, g := range []struct {
			name string
			raw  json.RawMessage
		}{{"data", v.Vdevs}, {"logs", v.Logs}, {"special", v.Special}, {"dedup", v.Dedup}, {"l2cache", v.L2cache}, {"spares", v.Spares}} {
			if g.raw != nil {
				if err := walk(g.raw, g.name, 0); err != nil {
					return err
				}
			}
		}
		if len(p.Nodes) == 0 && p.State != "UNAVAIL" {
			return invalid
		}
		out.Items = append(out.Items, p)
		return nil
	})
	if err != nil {
		return Inventory{}, err
	}
	return out, nil
}
