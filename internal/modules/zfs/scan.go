package zfs

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type Scan struct {
	reflowIndex   string
	reflowBlocked bool

	GUID     string  `json:"-"`
	Revision string  `json:"revision"`
	Kind     string  `json:"kind"`
	State    string  `json:"state"`
	Started  int64   `json:"started,omitempty"`
	Ended    int64   `json:"ended,omitempty"`
	Examined *uint64 `json:"examined,omitempty"`
	Total    *uint64 `json:"total,omitempty"`
	Errors   *uint64 `json:"errors,omitempty"`
}

func (s Scan) Idle() bool {
	return !s.reflowBlocked && s.Revision != "" && (s.State == "NONE" || s.State == "FINISHED" || s.State == "CANCELED")
}

func scan(v record) *Scan {
	s := &Scan{Kind: "UNKNOWN", State: "UNKNOWN"}
	var raw struct {
		Function, State string
		Started         int64                             `json:"start_time,string"`
		Ended           int64                             `json:"end_time,string"`
		Pause           uint64                            `json:"scrub_pause,string"`
		Examined        *uint64                           `json:"examined,string"`
		Total           *uint64                           `json:"to_examine,string"`
		Errors          *uint64                           `json:"errors,string"`
		ErrorState      json.RawMessage                   `json:"err_scrub_state"`
		Rebuild         map[string]struct{ State string } `json:"rebuild_stats"`
	}
	if v.Stats == nil {
		raw.Function = "NONE"
		raw.State = "NONE"
	} else if json.Unmarshal(v.Stats, &raw) != nil {
		return s
	}
	switch raw.Function {
	case "SCRUB", "RESILVER", "NONE":
		s.Kind = raw.Function
	default:
		return s
	}
	switch raw.State {
	case "NONE", "FINISHED", "CANCELED", "SCANNING":
		s.State = raw.State
	default:
		return s
	}
	s.Started, s.Ended, s.Examined, s.Total, s.Errors = raw.Started, raw.Ended, raw.Examined, raw.Total, raw.Errors
	if raw.Pause > 0 && raw.State == "SCANNING" {
		s.State = "PAUSED"
	}
	// 缺项表示没有附加扫描记录。显式空值或未知状态不能证明空闲。
	var errorState string
	if raw.ErrorState != nil && (json.Unmarshal(raw.ErrorState, &errorState) != nil || errorState != "NONE" && errorState != "FINISHED" && errorState != "CANCELED") {
		return &Scan{Kind: "ERRORSCRUB", State: "UNKNOWN"}
	}
	for _, r := range raw.Rebuild {
		if r.State != "COMPLETE" && r.State != "CANCELED" {
			return &Scan{Kind: "REBUILD", State: "UNKNOWN"}
		}
	}
	// 不把路径和硬件标识带到接口。摘要绑定池身份、配置代次和扫描报告。
	id, err := strconv.ParseUint(v.GUID, 10, 64)
	txg, configErr := strconv.ParseUint(v.Config, 10, 64)
	if configErr == nil && txg > 0 && err == nil && id > 0 && strconv.FormatUint(id, 10) == v.GUID && (v.State == "ONLINE" || v.State == "DEGRADED") {
		s.GUID = v.GUID
		// 进度计数在查询期间会变化，运行时只绑定本轮扫描，仍禁止写入。
		evidence := string(v.Stats)
		if s.State == "SCANNING" || s.State == "PAUSED" {
			evidence = fmt.Sprintf("%s|%s|%d", s.Kind, s.State, s.Started)
		}
		// 保留普通扫描进度供只读核对，同时让依赖空闲的写入和旧确认感知独立重排。
		if v.Expansion != nil {
			flow := reflow(v)
			s.reflowBlocked = !flow.Idle()
			evidence += "|" + flow.Revision
		}
		s.Revision = fmt.Sprintf("%x", sha256.Sum256([]byte(v.Name+"|"+v.GUID+"|"+v.Config+"|"+v.State+"|"+evidence)))
	}
	return s
}

// 只提取成功记录的命令时间，不从历史命令推断完成状态或回传原文。
func ScrubHistory(ctx context.Context, pool string) []string {
	if !poolName.MatchString(pool) {
		return nil
	}
	cmd := exec.CommandContext(ctx, "/usr/sbin/zpool", "history", pool)
	cmd.Env = []string{"LC_ALL=C", "TZ=UTC", "PATH=/usr/sbin:/usr/bin"}
	var out limitedOutput
	cmd.Stdout = &out
	if cmd.Run() != nil {
		return nil
	}
	return history(out.buf.String(), pool)
}
func history(raw, pool string) []string {
	var result []string
	for line := range strings.SplitSeq(raw, "\n") {
		stamp, command, ok := strings.Cut(line, " ")
		if !ok || command != "zpool scrub "+pool {
			continue
		}
		if at, err := time.Parse("2006-01-02.15:04:05", stamp); err == nil {
			result = append(result, at.Format(time.RFC3339))
		}
	}
	return result[max(0, len(result)-20):]
}
