package tasks

import (
	"context"
	"sort"
	"time"
)

type Task struct {
	Name      string   `json:"name"`
	Owner     string   `json:"owner"`
	Active    string   `json:"active"`
	Boot      string   `json:"boot"`
	Rules     []string `json:"rules"`
	Schedule  string   `json:"schedule"`
	NextState string   `json:"nextState"`
	Next      int64    `json:"next,omitempty"`
	Source    string   `json:"source,omitempty"`
}

type Inventory struct {
	Mode     string `json:"mode"`
	Partial  bool   `json:"partial"`
	Items    []Task `json:"items"`
	Upcoming []Task `json:"upcoming"`
	At       int64  `json:"at"`
}

type Reader func(context.Context) (Inventory, error)

func New(mode string) Reader {
	if mode == "mock" {
		return func(context.Context) (Inventory, error) {
			now := time.Now().UnixMilli()
			return snapshot("mock", []Task{
				{"qishu-demo.timer", "managed", "active", "enabled", []string{"OnActiveSec=1h"}, "known", "known", now + 3600000, ""},
				{"sample.timer", "external", "inactive", "disabled", []string{"OnCalendar=daily"}, "known", "na", 0, ""},
			}, false, now), nil
		}
	}
	return native
}

func snapshot(mode string, items []Task, partial bool, now int64) Inventory {
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	upcoming := []Task{}
	for _, t := range items {
		if t.Active == "readFailed" || t.Boot == "readFailed" ||
			t.Schedule == "failed" || t.NextState == "failed" ||
			t.Active == "unknown" || t.Boot == "unknown" ||
			t.Schedule == "unknown" || t.NextState == "unknown" || t.Owner == "unknown" {
			partial = true
		}
		if t.Active == "active" && t.NextState == "known" && t.Next > now {
			upcoming = append(upcoming, t)
		}
	}
	sort.SliceStable(upcoming, func(i, j int) bool { return upcoming[i].Next < upcoming[j].Next })
	return Inventory{mode, partial, items, upcoming[:min(5, len(upcoming))], now}
}
