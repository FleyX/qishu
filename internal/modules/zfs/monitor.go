package zfs

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"
)

type MonitorReader func(context.Context) Monitoring
type Monitoring struct {
	ARC    ARC    `json:"arc"`
	Events Events `json:"events"`
}
type ARC struct {
	State  string  `json:"state"`
	Size   *uint64 `json:"size,omitempty"`
	Target *uint64 `json:"target,omitempty"`
	Hits   *uint64 `json:"hits,omitempty"`
	Misses *uint64 `json:"misses,omitempty"`
}
type Events struct {
	State string  `json:"state"`
	Items []Event `json:"items"`
}
type Event struct {
	At       int64  `json:"at"`
	Class    string `json:"class"`
	Pool     string `json:"pool,omitempty"`
	Position string `json:"position,omitempty"`
	Unlinked bool   `json:"unlinked,omitzero"`
}

type Evidence struct {
	State string
	Items []EventReport
}
type EventReport struct {
	At          int64
	Class       string
	PoolID      uint64
	VdevID      uint64
	InvalidGUID bool
}

func NewMonitor(mode string, pools Reader, fetch func(context.Context) Evidence) MonitorReader {
	gate := make(chan struct{}, 1)
	return func(ctx context.Context) Monitoring {
		out := Monitoring{ARC{State: "unavailable"}, Events{"unavailable", []Event{}}}
		if mode != "native" {
			return out
		}
		out.ARC = readARC("/proc/spl/kstat/zfs/arcstats")
		ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		select {
		case gate <- struct{}{}:
			defer func() { <-gate }()
		case <-ctx.Done():
			out.Events.State = "failed"
			return out
		}
		e := fetch(ctx)
		out.Events.State = e.State
		if len(e.Items) > 0 {
			inv, err := pools(ctx)
			if err != nil || !inv.Available {
				out.Events.State = "partial"
				inv = Inventory{}
			}
			out.Events.Items = associate(inv, e.Items)
		}
		return out
	}
}

func readARC(path string) ARC {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ARC{State: "unavailable"}
	}
	if err != nil {
		return ARC{State: "failed"}
	}
	return parseARC(string(b))
}

func parseARC(raw string) ARC {
	a := ARC{State: "ok"}
	fields := map[string]**uint64{"size": &a.Size, "c": &a.Target, "hits": &a.Hits, "misses": &a.Misses}
	seen := map[string]bool{}
	for line := range strings.SplitSeq(raw, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		key := f[0]
		dst := fields[key]
		if dst == nil {
			continue
		}
		if seen[key] {
			*dst = nil
			continue
		}
		seen[key] = true
		if len(f) == 3 && f[1] == "4" {
			if n, err := strconv.ParseUint(f[2], 10, 64); err == nil {
				*dst = &n
			}
		}
	}
	missing := 0
	for _, v := range fields {
		if *v == nil {
			missing++
		}
	}
	if missing == len(fields) {
		a.State = "failed"
	} else if missing > 0 {
		a.State = "partial"
	}
	return a
}

// 仅由当前清单的唯一 GUID 关联，不信任事件中的名称、路径和历史盘符。
func associate(inv Inventory, reports []EventReport) []Event {
	type resource struct {
		pool      string
		positions map[uint64]string
	}
	byID := map[uint64]resource{}
	for _, p := range inv.Items {
		id, err := strconv.ParseUint(p.guid, 10, 64)
		if err != nil || id == 0 {
			continue
		}
		if _, ok := byID[id]; ok {
			byID[id] = resource{}
			continue
		}
		positions := map[uint64]string{}
		for _, n := range p.Nodes {
			v, err := strconv.ParseUint(n.guid, 10, 64)
			if err != nil || v == 0 {
				continue
			}
			if _, ok := positions[v]; ok {
				positions[v] = ""
			} else {
				positions[v] = n.Position
			}
		}
		byID[id] = resource{p.Name, positions}
	}
	out := make([]Event, 0, len(reports))
	for _, r := range reports {
		res := byID[r.PoolID]
		position := res.positions[r.VdevID]
		out = append(out, Event{At: r.At, Class: r.Class, Pool: res.pool, Position: position, Unlinked: r.InvalidGUID || (r.VdevID != 0 && position == "")})
	}
	return out
}
