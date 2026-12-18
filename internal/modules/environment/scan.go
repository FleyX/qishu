package environment

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"slices"
	"sync"
	"time"

	"qishu/internal/helper"
)

type Resource struct {
	Name       string `json:"name"`
	State      string `json:"state"`
	Reason     string `json:"reason"`
	Count      *int   `json:"count,omitempty"`
	Dependency string `json:"dependency,omitempty"`
	Installed  *bool  `json:"installed,omitempty"`
}

type Snapshot struct {
	Mode      string     `json:"mode"`
	System    string     `json:"system"`
	Privilege string     `json:"privilege"`
	Helper    *bool      `json:"helper,omitempty"`
	ScannedAt int64      `json:"scannedAt"`
	Stale     bool       `json:"stale"`
	Failed    bool       `json:"failed"`
	Software  []Software `json:"software"`
	Resources []Resource `json:"resources"`
}

type Scanner struct {
	mu   sync.Mutex
	mode string
	last Snapshot
}

func New(mode string) *Scanner { return &Scanner{mode: mode} }

// 软件包变更后旧快照不能再证明依赖仍缺失。等待在途扫描发布后再失效。
func (s *Scanner) Invalidate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.last = Snapshot{}
}

type Rescan struct {
	Collected func() error
	Publish   func(Snapshot) error
}

// 重扫在审计成功后才替换快照。普通读取不会刷新过期结果。
func (s *Scanner) Read(ctx context.Context, admin bool, scan *Rescan) (snapshot Snapshot, err error) {
	if !s.mu.TryLock() {
		return Snapshot{}, errors.New("扫描中")
	}
	defer s.mu.Unlock()
	if scan != nil {
		defer func() {
			if err != nil && !errors.Is(err, context.Canceled) {
				s.last.Failed = true
			}
		}()
	}
	if s.last.ScannedAt == 0 || scan != nil {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		v := Snapshot{Mode: s.mode, Privilege: "ordinary"}
		switch s.mode {
		case "native":
			v.System = runtime.GOOS + "/" + runtime.GOARCH
			v.Resources = inspect(ctx, "/")
			v.Software = nativeSoftware(ctx)
		case "mock":
			v.System = "Linux/amd64"
			v.Software = host{}.inventory(true)
			for i, p := range probes {
				v.Resources = append(v.Resources, Resource{p.name, []string{"manageable", "partial", "readonly", "readonly", "readonly"}[i], "simulated", new(i), "/" + p.bin, new(true)})
			}
		default:
			return Snapshot{}, errors.New("未知模式")
		}
		if scan != nil {
			if err := scan.Collected(); err != nil {
				return Snapshot{}, err
			}
		}
		v.Helper = new(s.mode == "mock" || helper.Available(ctx))
		if err := ctx.Err(); err != nil {
			return Snapshot{}, err
		}
		v.ScannedAt = time.Now().UnixMilli()
		if scan != nil {
			if err := scan.Publish(v); err != nil {
				return Snapshot{}, err
			}
		}
		s.last = v
	}
	v := s.last
	v.Stale = v.Failed || time.Since(time.UnixMilli(v.ScannedAt)) >= 5*time.Minute
	if !admin {
		v.Helper = nil
		v.Software = slices.Clone(v.Software)
		for i := range v.Software {
			v.Software[i].Checks = nil
			v.Software[i].Version = ""
		}
		v.Resources = slices.Clone(v.Resources)
		for i := range v.Resources {
			v.Resources[i].Dependency = ""
			v.Resources[i].Installed = nil
		}
	}
	return v, nil
}

func Doctor(ctx context.Context, mode string, w io.Writer) error {
	v, err := New(mode).Read(ctx, true, nil)
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "mode=%s system=%s privilege=%s helper=%t\n", mode, v.System, v.Privilege, *v.Helper)
	if !*v.Helper {
		fmt.Fprintln(w, "Helper 不可用，特权诊断受限")
	}
	for _, row := range v.Software {
		fmt.Fprintf(w, "package=%s category=%s state=%s version=%s features=%v checks=%v\n", row.Name, row.Category, row.State, row.Version, row.Features, row.Checks)
	}
	for _, r := range v.Resources {
		fmt.Fprintf(w, "%s state=%s reason=%s dependency=%s", r.Name, r.State, r.Reason, r.Dependency)
		switch {
		case r.Installed == nil:
			fmt.Fprint(w, " 无法确认依赖")
		case !*r.Installed:
			fmt.Fprintf(w, " 缺失，无法使用该工具管理 %s", r.Name)
		}
		if r.Count != nil {
			fmt.Fprintf(w, " count=%d", *r.Count)
		}
		fmt.Fprintln(w)
	}
	return nil
}
