package zfs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type VolumeRequest struct {
	Action    string `json:"action"`
	Name      string `json:"name"`
	MiB       uint64 `json:"mib"`
	Ticket    string `json:"ticket,omitempty"`
	Confirmed bool   `json:"confirmed,omitempty"`
}
type VolumeResult struct {
	Code      string `json:"code"`
	Current   string `json:"current"`
	Target    string `json:"target"`
	Available string `json:"available"`
	Ticket    string `json:"ticket,omitempty"`
}

var volumeName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.:-]*(/[A-Za-z0-9_][A-Za-z0-9_.:-]*)+$`)

func (q VolumeRequest) Valid() bool {
	return (q.Action == "create" || q.Action == "grow") && len(q.Name) < 256 && volumeName.MatchString(q.Name) && q.MiB > 0 && q.MiB < 1<<43 && ((!q.Confirmed && q.Ticket == "") || (q.Confirmed && version.MatchString(q.Ticket)))
}

type volumeState struct {
	pool, parent, volume, config string
	members                      string
	current, available, block    uint64
}
type grant struct {
	owner   string
	request VolumeRequest
	state   volumeState
	until   time.Time
}

// Helper 的设备执行槽串行访问，重启后所有未提交票据自然失效。
type VolumeManager struct{ pending map[string]grant }

func (m *VolumeManager) Change(ctx context.Context, owner string, q VolumeRequest) VolumeResult {
	return m.change(ctx, owner, q, inspectVolume, invoke)
}

type volumeRunner func(context.Context, string, ...string) ([]byte, error)

func (m *VolumeManager) change(ctx context.Context, owner string, q VolumeRequest, inspect func(context.Context, string) (volumeState, bool), run volumeRunner) VolumeResult {
	out := VolumeResult{Code: "unsafe"}
	if !q.Valid() || !version.MatchString(owner) {
		return out
	}
	ticket := q.Ticket
	q.Ticket = ""
	q.Confirmed = false
	g := m.pending[ticket]
	if ticket != "" {
		delete(m.pending, ticket)
		out.Code = "changed"
		if g.owner != owner || g.request != q || !time.Now().Before(g.until) {
			return out
		}
	}
	s, ok := inspect(ctx, q.Name)
	if !ok || ctx.Err() != nil {
		return out
	}
	if ticket != "" && s != g.state {
		switch {
		case s.pool != g.state.pool || s.parent != g.state.parent || s.volume != g.state.volume:
			out.Code = "identity"
		case s.current != g.state.current || s.available != g.state.available:
			out.Code = "capacityChanged"
		default:
			out.Code = "configChanged"
		}
		return out
	}
	if q.Action == "create" && s.volume != "" {
		out.Code = "exists"
		return out
	}
	target := q.MiB << 20
	if q.Action == "grow" && (s.volume == "" || s.block == 0 || target%s.block != 0) {
		return out
	}
	if target <= s.current {
		out.Code = "size"
		return out
	}
	if target-s.current > s.available {
		out.Code = "space"
		return out
	}
	out.Current = strconv.FormatUint(s.current, 10)
	out.Available = strconv.FormatUint(s.available, 10)
	out.Target = strconv.FormatUint(target, 10)
	if ticket == "" {
		if m.pending == nil {
			m.pending = map[string]grant{}
		}
		now := time.Now()
		for k, v := range m.pending {
			if !now.Before(v.until) {
				delete(m.pending, k)
			}
		}
		if len(m.pending) >= 256 {
			out.Code = "unavailable"
			return out
		}
		var b [32]byte
		rand.Read(b[:])
		out.Ticket = hex.EncodeToString(b[:])
		m.pending[out.Ticket] = grant{owner, q, s, now.Add(2 * time.Minute)}
		out.Code = "ok"
		return out
	}
	if !time.Now().Before(g.until) || ctx.Err() != nil {
		return out
	}
	args := []string{"create", "-V", out.Target, q.Name}
	if q.Action == "grow" {
		args = []string{"set", "volsize=" + out.Target, q.Name}
	}
	_, err := run(ctx, zfsTool, args...)
	after, verified := inspect(ctx, q.Name)
	out.Code = "unknown"
	// 容量、预留和可用量会随写入变化，成员实例及拓扑必须保持不变。
	if verified && after.members == s.members && after.pool == s.pool && after.parent == s.parent && after.volume != "" && (s.volume == "" || s.volume == after.volume) && after.current == target && err == nil && ctx.Err() == nil {
		out.Code = "ok"
	}
	return out
}

func inspectVolume(ctx context.Context, name string) (volumeState, bool) {
	var s volumeState
	pool, _, _ := strings.Cut(name, "/")
	before, err := poolIdentity(ctx, pool)
	if err != nil || before.statusGUID == "" {
		return s, false
	}
	raw, err := invoke(ctx, zfsTool, "list", "-Hpr", "-t", "filesystem,volume", "-o", "name,type,guid,available,volsize,volblocksize,readonly,quota,refquota,reservation,refreservation,volmode,compression,sync,encryption,keystatus,copies", pool)
	if err != nil {
		return s, false
	}
	after, err := poolIdentity(ctx, pool)
	if err != nil || after != before {
		return s, false
	}
	s.pool = before.statusGUID
	s.members = before.revision
	return parseVolume(strings.TrimSuffix(string(raw), "\n"), name, s)
}

func validGUID(v string) bool {
	n, e := strconv.ParseUint(v, 10, 64)
	return e == nil && n > 0
}
func parseVolume(raw, name string, s volumeState) (volumeState, bool) {
	parent := name[:strings.LastIndexByte(name, '/')]
	for line := range strings.SplitSeq(raw, "\n") {
		a := strings.Split(line, "\t")
		if len(a) != 17 || !validGUID(a[2]) {
			return s, false
		}
		if a[0] != name && a[0] != parent {
			continue
		}
		if a[6] != "off" || a[14] != "off" {
			return s, false
		}
		s.config += line + "\n"
		if a[0] == parent {
			if a[1] != "filesystem" || s.parent != "" {
				return s, false
			}
			s.parent = a[2]
			var err error
			s.available, err = strconv.ParseUint(a[3], 10, 64)
			if err != nil {
				return s, false
			}
		} else {
			if a[1] != "volume" || s.volume != "" {
				return s, false
			}
			s.volume = a[2]
			var err error
			s.current, err = strconv.ParseUint(a[4], 10, 63)
			if err != nil {
				return s, false
			}
			s.block, err = strconv.ParseUint(a[5], 10, 64)
			if err != nil || s.current == 0 || s.block == 0 || s.current%s.block != 0 {
				return s, false
			}
		}
	}
	return s, s.parent != ""
}
