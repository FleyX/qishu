package zfs

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type DatasetReader func(context.Context, bool) (Datasets, error)
type Datasets struct {
	Mode      string    `json:"mode"`
	Available bool      `json:"available"`
	Partial   bool      `json:"partial"`
	Failed    []string  `json:"failed"`
	Skipped   []string  `json:"skipped"`
	Items     []Dataset `json:"items"`
}
type Dataset struct {
	Name       string     `json:"name"`
	Kind       string     `json:"kind"`
	Used       *uint64    `json:"used,omitempty"`
	Available  *uint64    `json:"available,omitempty"`
	Referenced *uint64    `json:"referenced,omitempty"`
	Properties []Property `json:"properties"`
}
type Property struct {
	Name   string `json:"name"`
	Value  string `json:"value,omitempty"`
	Source string `json:"source"`
	From   string `json:"from,omitempty"`
}

const zfsTool = "/usr/sbin/zfs"
const fields = "used,available,referenced,quota,reservation,compression,mountpoint,recordsize,atime,readonly,sync,volsize,volblocksize"

func NewDatasets(mode string, pools Reader) DatasetReader {
	gate := make(chan struct{}, 1)
	return func(ctx context.Context, admin bool) (Datasets, error) {
		out := Datasets{Mode: mode, Items: []Dataset{}, Failed: []string{}, Skipped: []string{}}
		if mode == "mock" {
			out.Available = true
			for _, name := range []string{"demo", "demo/data", "demo/data/vol"} {
				d := Dataset{Name: name, Kind: "filesystem", Used: new(uint64(4096)), Available: new(uint64(1 << 30)), Referenced: new(uint64(1024)), Properties: []Property{{"compression", "lz4", "inherited", "demo"}}}
				if name == "demo" {
					d.Properties[0] = Property{"compression", "lz4", "local", ""}
				}
				if strings.HasSuffix(name, "/vol") {
					d.Kind = "volume"
					d.Properties = append(d.Properties, Property{"volsize", "8388608", "local", ""})
				} else if admin {
					d.Properties = append(d.Properties, Property{"mountpoint", "/srv/" + name, "local", ""})
				}
				out.Items = append(out.Items, d)
			}
			return out, nil
		}
		ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		select {
		case gate <- struct{}{}:
			defer func() { <-gate }()
		case <-ctx.Done():
			return out, ctx.Err()
		}
		if _, err := os.Stat(zfsTool); errors.Is(err, os.ErrNotExist) {
			return out, nil
		} else if err != nil {
			return out, err
		}
		inv, err := pools(ctx)
		if err != nil || !inv.Available {
			return out, err
		}
		out.Available = true
		out.readPools(ctx, inv.Items, admin, func(p Pool) ([]byte, error) {
			return invoke(ctx, zfsTool, "get", "-j", "-p", "-t", "filesystem,volume", "-r", fields, p.Name)
		})
		if out.Partial && len(out.Items) == 0 {
			return out, errors.New("dataset read failed")
		}
		return out, nil
	}
}

// 主动查询按池保留可核实的行，一个池不可读不应抹掉其他池的清单。
func (out *Datasets) readPools(ctx context.Context, pools []Pool, admin bool, read func(Pool) ([]byte, error)) {
	for _, p := range pools {
		if !checkedPool(p, os.ReadFile, true) {
			out.Skipped = append(out.Skipped, p.Name)
			continue
		}
		if ctx.Err() != nil {
			out.Partial = true
			out.Failed = append(out.Failed, p.Name)
			continue
		}
		raw, err := read(p)
		var result Datasets
		result.add(raw, p.Name, admin)
		out.Items = append(out.Items, result.Items...)
		if err != nil || result.Partial {
			out.Partial = true
			out.Failed = append(out.Failed, p.Name)
		}
	}
}

// 元数据不一定命中缓存。运行时电源 active 不能证明盘片正在旋转。
func safePool(p Pool, read func(string) ([]byte, error)) bool {
	return checkedPool(p, read, false)
}

// 主动读取不依赖转速信息，拓扑缺失或设备类型未知仍应阻断。
func checkedPool(p Pool, read func(string) ([]byte, error), active bool) bool {
	// 位置由池解析器按前序生成。逐个检查直接子节点，其他分支的磁盘不能证明空分支安全。
	children := make(map[string]int)
	kinds := make(map[string]string)
	for _, n := range p.Nodes {
		i := strings.LastIndexByte(n.Position, '.')
		if i < 1 {
			return false
		}
		parent := n.Position[:i]
		if n.Position[i+1:] != strconv.Itoa(children[parent]) {
			return false
		}
		switch parent {
		case "data":
			if n.Position != "data.0" || n.Kind != "root" {
				return false
			}
		case "logs", "special", "dedup", "l2cache", "spares":
		default:
			if kinds[parent] == "" || kinds[parent] == "disk" {
				return false
			}
		}
		children[parent]++
		kinds[n.Position] = n.Kind
		switch n.Kind {
		case "root":
			if parent != "data" {
				return false
			}
		case "mirror", "raidz", "draid":
		case "disk":
			if n.Disk == "" {
				return false
			}
			if active {
				continue
			}
			v, err := read("/sys/block/" + n.Disk + "/queue/rotational")
			if err != nil || string(v) != "0\n" {
				return false
			}
		default:
			return false
		}
	}
	for pos, kind := range kinds {
		if kind != "disk" && kind != "root" && children[pos] < 2 {
			return false
		}
	}
	return children["data.0"] > 0
}

type nativeProperty struct {
	Value  string
	Source struct{ Type, Data string }
}

var datasetName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:-]*(/[A-Za-z0-9_.: -]+)*$`)
var propertyValue = regexp.MustCompile(`^[a-zA-Z0-9_.:-]+$`)

func (out *Datasets) add(raw []byte, pool string, admin bool) {
	var doc struct{ Datasets map[string]json.RawMessage }
	if json.Unmarshal(raw, &doc) != nil || len(doc.Datasets) == 0 {
		out.Partial = true
		return
	}
	names := make([]string, 0, len(doc.Datasets))
	for name := range doc.Datasets {
		names = append(names, name)
	}
	// 分量排序让父节点及其整个子树连续，即使存在名称前缀相同的兄弟。
	sort.Slice(names, func(i, j int) bool {
		return strings.ReplaceAll(names[i], "/", "\x00") < strings.ReplaceAll(names[j], "/", "\x00")
	})
	seen := map[string]string{}
	for _, name := range names {
		var r struct {
			Name, Type string
			Properties map[string]json.RawMessage
		}
		if json.Unmarshal(doc.Datasets[name], &r) != nil || r.Name != name || strings.SplitN(name, "/", 2)[0] != pool || !datasetName.MatchString(name) || (r.Type != "FILESYSTEM" && r.Type != "VOLUME") {
			out.Partial = true
			continue
		}
		if i := strings.LastIndexByte(name, '/'); i >= 0 && seen[name[:i]] != "FILESYSTEM" {
			out.Partial = true
		}
		seen[name] = r.Type
		d := Dataset{Name: name, Kind: strings.ToLower(r.Type), Properties: []Property{}}
		for key, dest := range map[string]**uint64{"used": &d.Used, "available": &d.Available, "referenced": &d.Referenced} {
			var v nativeProperty
			if json.Unmarshal(r.Properties[key], &v) != nil {
				out.Partial = true
				continue
			}
			n, err := strconv.ParseUint(v.Value, 10, 64)
			if err != nil {
				out.Partial = true
				continue
			}
			*dest = &n
		}
		for _, key := range strings.Split(fields, ",")[3:] {
			switch key {
			case "volsize", "volblocksize":
				if d.Kind != "volume" {
					continue
				}
			case "mountpoint":
				if !admin {
					continue
				}
				fallthrough
			case "quota", "recordsize", "atime":
				if d.Kind != "filesystem" {
					continue
				}
			}
			p := Property{Name: key, Source: "unknown"}
			var v nativeProperty
			if json.Unmarshal(r.Properties[key], &v) == nil && v.Value != "" && v.Value != "-" && (key == "mountpoint" || propertyValue.MatchString(v.Value)) {
				p.Value = v.Value
				switch v.Source.Type {
				case "LOCAL", "DEFAULT", "RECEIVED", "TEMPORARY":
					p.Source = strings.ToLower(v.Source.Type)
				case "INHERITED":
					if seen[v.Source.Data] == "FILESYSTEM" && strings.HasPrefix(name, v.Source.Data+"/") {
						p.Source = "inherited"
						p.From = v.Source.Data
					}
				}
			} else {
				out.Partial = true
			}
			d.Properties = append(d.Properties, p)
		}
		out.Items = append(out.Items, d)
	}
}
