package zfs

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"
)

type Snapshot struct {
	ScheduleID string `json:"scheduleId,omitempty"`
	Schedule   string `json:"schedule,omitempty"`
	Name       string `json:"name"`
	Dataset    string `json:"dataset"`
	CreatedAt  int64  `json:"createdAt"`
	Used       uint64 `json:"used"`
	Origin     string `json:"origin"`
	identity   string
}
type SnapshotPool struct {
	Pool   string `json:"pool"`
	Ticket string `json:"ticket,omitempty"`
	ID     string `json:"-"`
}
type Snapshots struct {
	Mode      string         `json:"mode"`
	Available bool           `json:"available"`
	Items     []Snapshot     `json:"items"`
	Failed    []string       `json:"failed"`
	Skipped   []SnapshotPool `json:"skipped"`
}

// 发送接收可能保留快照 GUID，归属证据还须绑定本地池、数据集和创建事务。
func SnapshotIdentity(poolID, datasetID, id, txg string) string {
	return strings.Join([]string{poolID, datasetID, id, txg}, ":")
}
func (out Snapshots) Attribute(records map[string]string, owner func(string) (string, string)) {
	for i := range out.Items {
		s := &out.Items[i]
		s.Origin, s.Schedule, s.ScheduleID = "unknown", "", ""
		if s.identity == "" {
			continue
		}
		var policy, id string
		if owner != nil {
			policy, id = owner(s.identity)
		}
		scheduled := policy != "" && id != ""
		// 冲突证据不能被独立任务的记录覆盖。
		switch records[s.identity] {
		case "snapshotCreated":
			s.Origin = "qishu"
		case "externalSnapshotCreated":
			if !scheduled {
				s.Origin = "external"
			}
		case "":
			if scheduled {
				s.Origin, s.Schedule, s.ScheduleID = "qishu", policy, id
			}
		}
	}
}

type SnapshotReader func(context.Context, SnapshotPool, func() error) (Snapshots, error)

func NewSnapshots(pools Reader) SnapshotReader { return snapshotReader(pools, nil) }

type PointIdentity struct {
	PoolID, GUID, TXG string
	Created           int64
}

func ProtectionPoints(ctx context.Context, pools Reader) (map[string]PointIdentity, Snapshots, error) {
	points := map[string]PointIdentity{}
	inv, err := snapshotReader(pools, points)(ctx, SnapshotPool{}, nil)
	return points, inv, err
}

func snapshotReader(pools Reader, points map[string]PointIdentity) SnapshotReader {
	gate := make(chan struct{}, 1)
	return func(ctx context.Context, target SnapshotPool, authorize func() error) (Snapshots, error) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		select {
		case gate <- struct{}{}:
			defer func() { <-gate }()
		case <-ctx.Done():
			return Snapshots{}, ctx.Err()
		}
		if pools == nil {
			return Snapshots{}, invalid
		}
		inv, err := pools(ctx)
		if err != nil {
			return Snapshots{}, err
		}
		if inv.Mode == "native" {
			if _, err := os.Stat(zfsTool); err != nil {
				inv.Available = false
			}
		}
		// 上一个池的读取可能耗时，下一池的避唤醒判断使用最近一次核对的拓扑。
		current := inv
		safe := func(p Pool) bool {
			for _, latest := range current.Items {
				if latest.Name == p.Name && latest.guid == p.guid {
					return safePool(latest, os.ReadFile)
				}
			}
			return false
		}
		return readSnapshots(inv, target, authorize, safe, func(p Pool) (string, error) {
			fields := "name,type,guid,createtxg,creation,used"
			if points != nil {
				fields += ",receive_resume_token,defer_destroy"
			}
			raw, readErr := invoke(ctx, zfsTool, "list", "-Hpr", "-t", "filesystem,volume,snapshot", "-o", fields, p.Name)
			after, err := pools(ctx)
			current = Inventory{}
			if err == nil && after.Available {
				current = after
				for _, latest := range after.Items {
					if latest.Name == p.Name && latest.guid == p.guid {
						if points != nil && readErr == nil {
							return collectPoints(p, string(raw), points)
						}
						return string(raw), readErr
					}
				}
			}
			return "", invalid
		})
	}
}

func readSnapshots(inv Inventory, target SnapshotPool, authorize func() error, safe func(Pool) bool, list func(Pool) (string, error)) (Snapshots, error) {
	out := Snapshots{Mode: inv.Mode, Available: inv.Available, Items: []Snapshot{}, Skipped: []SnapshotPool{}, Failed: []string{}}
	wake := target.Pool != ""
	if !inv.Available || inv.Mode == "mock" {
		if wake {
			return out, invalid
		}
		if inv.Available {
			out.Items = append(out.Items, Snapshot{Name: "demo/data@sample", Dataset: "demo/data", CreatedAt: 1700000000000, Origin: "unknown"})
		}
		return out, nil
	}
	success := 0
	counts := map[string]int{}
	for _, p := range inv.Items {
		counts[p.Name]++
	}
	for _, p := range inv.Items {
		if wake && p.Name != target.Pool {
			continue
		}
		if counts[p.Name] != 1 || !poolName.MatchString(p.Name) || !guid(p.guid) {
			out.Failed = append(out.Failed, p.Name)
			continue
		}
		if wake {
			if p.guid != target.ID {
				return out, invalid
			}
			if err := authorize(); err != nil {
				return out, err
			}
		} else if !safe(p) {
			out.Skipped = append(out.Skipped, SnapshotPool{Pool: p.Name, ID: p.guid})
			continue
		}
		raw, err := list(p)
		if err == nil {
			var items []Snapshot
			items, err = parseSnapshots(p, raw)
			if err == nil {
				out.Items = append(out.Items, items...)
				success++
				continue
			}
		}
		out.Failed = append(out.Failed, p.Name)
	}
	if success == 0 && (wake || len(out.Failed) > 0) {
		out.Available = false
	}
	return out, nil
}

func parseSnapshots(p Pool, raw string) ([]Snapshot, error) {
	ids := map[string]string{}
	var items []Snapshot
	txgs := map[string]string{}
	for line := range strings.SplitSeq(strings.TrimSuffix(raw, "\n"), "\n") {
		f := strings.Split(line, "\t")
		if len(f) != 6 || !guid(f[2]) || ids[f[0]] != "" {
			return nil, invalid
		}
		name, kind, id := f[0], f[1], f[2]
		ds, short, snap := strings.Cut(name, "@")
		if !datasetName.MatchString(ds) || strings.SplitN(ds, "/", 2)[0] != p.Name {
			return nil, invalid
		}
		ids[name] = id
		if !snap {
			if kind != "filesystem" && (kind != "volume" || name == p.Name) {
				return nil, invalid
			}
			continue
		}
		created, e := strconv.ParseInt(f[4], 10, 64)
		used, u := strconv.ParseUint(f[5], 10, 64)
		if kind != "snapshot" || short == "" || strings.ContainsAny(short, "@/#") || !guid(f[3]) || e != nil || created < 0 || created > 253402300799 || u != nil {
			return nil, invalid
		}
		txgs[name] = f[3]
		items = append(items, Snapshot{Name: name, Dataset: ds, CreatedAt: created * 1000, Used: used, Origin: "unknown"})
	}
	if ids[p.Name] == "" {
		return nil, invalid
	}
	for i, s := range items {
		if ids[s.Dataset] == "" {
			return nil, invalid
		}
		items[i].identity = SnapshotIdentity(p.guid, ids[s.Dataset], ids[s.Name], txgs[s.Name])
	}
	return items, nil
}

// 整池清单通过身份和层级校验后才发布，接收中断和延迟销毁不能作为可用副本。
func collectPoints(p Pool, raw string, points map[string]PointIdentity) (string, error) {
	rows := strings.Split(strings.TrimSuffix(raw, "\n"), "\n")
	batch := map[string]PointIdentity{}
	for i, line := range rows {
		f := strings.Split(line, "\t")
		if len(f) != 8 || !guid(f[3]) || f[1] == "snapshot" && f[7] != "off" && f[7] != "on" || f[1] != "snapshot" && f[6] != "-" {
			return "", invalid
		}
		rows[i] = strings.Join(f[:6], "\t")
		if f[1] == "snapshot" && f[7] == "on" {
			continue
		}
		batch[f[0]] = PointIdentity{PoolID: p.guid, GUID: f[2], TXG: f[3]}
	}
	clean := strings.Join(rows, "\n")
	items, err := parseSnapshots(p, clean)
	if err != nil {
		return "", err
	}
	for _, item := range items {
		v, ok := batch[item.Name]
		if !ok {
			continue
		}
		v.Created = item.CreatedAt
		batch[item.Name] = v
	}
	for name, v := range batch {
		points[name] = v
	}
	return clean, nil
}
