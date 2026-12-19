package disks

import (
	"bufio"
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json/v2"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
)

const smartStore = "/var/lib/qishu-smart"

var sourceName = regexp.MustCompile(`^(manual|qishu-smart_[a-z0-9_]{1,33}\.timer)$`)
var runID = regexp.MustCompile(`^[a-f0-9]{32}$`)

type TestRecord struct {
	Timer  string `json:"timer"`
	Run    string `json:"run"`
	Target string `json:"target"`
	Device string `json:"device"`
	Test   string `json:"test"`
	State  string `json:"state"`
	At     int64  `json:"at"`
	End    int64  `json:"end"`
	Size   int    `json:"size"`
}
type TestHistory struct {
	Items   []TestRecord `json:"items"`
	Partial bool         `json:"partial"`
}
type entry [3]uint64
type evidence struct {
	TestRecord
	Attempt int64   `json:"attempt"`
	Prior   []entry `json:"prior,omitzero"`
	Checked int64   `json:"checked"`
}

func newManual(q Check) evidence {
	var id [16]byte
	rand.Read(id[:])
	return evidence{TestRecord: TestRecord{Timer: "manual", Run: hex.EncodeToString(id[:]), Target: q.Fingerprint, Device: q.Name, Test: q.Test, Size: 1, At: time.Now().UnixMilli()}}
}
func trusted(path string, dir bool, uid uint32) bool {
	st, err := os.Lstat(path)
	if err != nil || st.Mode().Perm()&0077 != 0 || st.Sys().(*syscall.Stat_t).Uid != uid {
		return false
	}
	if dir {
		return st.IsDir()
	}
	return st.Mode().IsRegular() && st.Sys().(*syscall.Stat_t).Nlink == 1
}
func (r evidence) append(root string, uid uint32) error {
	if err := os.Mkdir(root, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	if !trusted(root, true, uid) || !sourceName.MatchString(r.Timer) {
		return os.ErrPermission
	}
	path := filepath.Join(root, r.Timer+".jsonl")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if !trusted(path, false, uid) {
		return os.ErrPermission
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if _, err = f.Write(append(b, '\n')); err != nil {
		return err
	}
	return f.Sync()
}
func (r evidence) valid(source string) bool {
	if r.Timer != source || !runID.MatchString(r.Run) || !digest.MatchString(r.Target) || r.Device != "" && (!physical.MatchString(r.Device) || len(r.Device) > 32) || r.Test != "short" && r.Test != "long" || r.At <= 0 || r.End < r.At || r.Size < 0 || r.Size > 32 || len(r.Prior) > 21 {
		return false
	}
	if r.Attempt != 0 && (r.Attempt < r.At || r.Attempt > r.End) || r.Checked != 0 && r.Checked < r.End {
		return false
	}
	switch r.State {
	case "passed", "failed", "inProgress":
		return r.Checked >= r.End
	case "unknown":
		return true
	case "started", "startFailed":
		return r.Attempt > 0 && r.Checked == 0
	case "running", "busy", "sleeping", "powerUnknown", "identity", "changed", "tool", "unsupported", "unverified":
		return r.Checked == 0
	}
	return false
}
func readHistory(root string, uid uint32) ([]evidence, bool) {
	if _, err := os.Lstat(root); errors.Is(err, os.ErrNotExist) {
		return nil, false
	}
	if !trusted(root, true, uid) {
		return nil, true
	}
	dir, err := os.Open(root)
	if err != nil {
		return nil, true
	}
	defer dir.Close()
	names, err := dir.Readdirnames(513)
	partial := err != nil && err != io.EOF || len(names) > 512
	var rows []evidence
	budget := int64(16 << 20)
	for _, name := range names {
		source, ok := strings.CutSuffix(name, ".jsonl")
		if !ok || !sourceName.MatchString(source) {
			partial = true
			continue
		}
		path := filepath.Join(root, name)
		if !trusted(path, false, uid) {
			partial = true
			continue
		}
		f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
		if err != nil {
			partial = true
			continue
		}
		st, err := f.Stat()
		if err != nil || st.Size() > budget {
			partial = true
			f.Close()
			continue
		}
		budget -= st.Size()
		scan := bufio.NewScanner(io.LimitReader(f, st.Size()))
		seen := map[string]int{}
		for scan.Scan() {
			var r evidence
			if json.Unmarshal(scan.Bytes(), &r) != nil || !r.valid(source) {
				partial = true
				continue
			}
			key := r.Run + r.Target
			i, exists := seen[key]
			if r.Checked == 0 && !exists {
				seen[key] = len(rows)
				rows = append(rows, r)
				continue
			}
			if !exists || r.Checked == 0 || rows[i].At != r.At || rows[i].Test != r.Test || rows[i].End != r.End || rows[i].Device != r.Device || rows[i].Attempt != r.Attempt || !rows[i].pending() || r.Checked < rows[i].Checked {
				partial = true
				continue
			}
			rows[i].State = r.State
			rows[i].Checked = r.Checked
		}
		partial = partial || scan.Err() != nil
		f.Close()
	}
	slices.SortStableFunc(rows, func(a, b evidence) int { return cmp.Compare(b.At, a.At) })
	return rows, partial
}
func History() TestHistory {
	rows, partial := readHistory(smartStore, 0)
	out := TestHistory{Partial: partial || len(rows) > 2000}
	seen := map[string]bool{}
	for _, r := range rows[:min(2000, len(rows))] {
		// 新一次尝试截断了旧记录的可核对区间，不能一直显示进行中。
		if seen[r.Target] && r.pending() {
			r.State = "unknown"
		}
		if r.Attempt > 0 && r.State != "startFailed" {
			seen[r.Target] = true
		}
		out.Items = append(out.Items, r.TestRecord)
	}
	return out
}

func (r evidence) pending() bool {
	return r.State == "started" || r.State == "inProgress" || r.State == "unknown" && r.Checked > 0
}

// 日志满时仅接受能辨认的一位滚动。相同的首项可能是旧记录，保持未知。
func addedReport(before, after []entry) bool {
	if len(after) == 0 || before == nil {
		return false
	}
	if len(before) > 0 && after[0][2] < before[0][2] {
		return false
	}
	if len(after) == len(before)+1 {
		return slices.Equal(after[1:], before)
	}
	return (len(before) == 20 || len(before) == 21) && len(after) == len(before) && after[0] != before[0] && slices.Equal(after[1:], before[:len(before)-1])
}

// 只在同一稳定身份的最近一次启动上追加核对结果。跳过不会取得在途自检的归属。
func reconcileTest(rows []evidence, id string, log []entry, report *SelfTest, now int64) *evidence {
	var candidate *evidence
	for _, r := range rows {
		if r.Target != id || r.Attempt == 0 || r.State == "startFailed" {
			continue
		}
		if candidate != nil {
			if r.Attempt >= candidate.Attempt || r.End > candidate.Attempt {
				return nil
			}
			continue
		}
		if !r.pending() || now < r.End {
			return nil
		}
		candidate = &r
	}
	if candidate == nil {
		return nil
	}
	r := candidate
	state := "unknown"
	if report != nil && r.Prior != nil && log != nil {
		if report.State == "running" && (report.Kind == "unknown" || report.Kind == r.Test) && slices.Equal(log, r.Prior) {
			state = "inProgress"
		}
		if (report.State == "passed" || report.State == "failed") && report.Kind == r.Test && addedReport(r.Prior, log) {
			state = report.State
		}
	}
	if state == r.State {
		return nil
	}
	r.State = state
	r.Checked = now
	return r
}
