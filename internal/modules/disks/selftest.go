package disks

import (
	"encoding/json/v2"
	"time"
)

type SelfTest struct {
	Kind     string `json:"kind"`
	State    string `json:"state"`
	Progress *int   `json:"progress,omitempty"`
}

type smartValue struct {
	Value *uint8 `json:"value"`
}
type testLog struct {
	smartHealth
	ATA struct {
		Caps struct {
			Supported *bool `json:"self_tests_supported"`
		} `json:"capabilities"`
		Test struct {
			Status smartValue `json:"status"`
		} `json:"self_test"`
	} `json:"ata_smart_data"`
	Log struct {
		Standard struct {
			Count *int `json:"count"`
			Table []struct {
				Hours  *uint64    `json:"lifetime_hours"`
				Type   smartValue `json:"type"`
				Status smartValue `json:"status"`
			} `json:"table"`
		} `json:"standard"`
	} `json:"ata_smart_self_test_log"`
	NVMe struct {
		Operation smartValue `json:"current_self_test_operation"`
		Progress  *int       `json:"current_self_test_completion_percent"`
		Table     []struct {
			Hours  *uint64    `json:"power_on_hours"`
			Code   smartValue `json:"self_test_code"`
			Result smartValue `json:"self_test_result"`
		} `json:"table"`
	} `json:"nvme_self_test_log"`
}

func testKind(v *uint8) string {
	if v != nil {
		switch *v {
		case 1:
			return "short"
		case 2:
			return "long"
		}
	}
	return "unknown"
}

// 只展示设备最新记录。空日志、被中断和保留状态都不能证明通过。
func (l testLog) report(kind string) (*SelfTest, bool) {
	r := &SelfTest{Kind: "unknown", State: "unknown"}
	if kind == "nvme" {
		n := l.NVMe
		if n.Operation.Value == nil {
			return r, false
		}
		if *n.Operation.Value != 0 {
			r.Kind = testKind(n.Operation.Value)
			r.State = "running"
			if p := n.Progress; p != nil && *p >= 0 && *p <= 100 {
				r.Progress = p
			}
			return r, false
		}
		if len(n.Table) > 0 {
			row := n.Table[0]
			r.Kind = testKind(row.Code.Value)
			if v := row.Result.Value; v != nil && row.Code.Value != nil {
				switch *v {
				case 0:
					r.State = "passed"
				case 5, 6, 7:
					r.State = "failed"
				}
			}
		}
		return r, true
	}
	supported := l.ATA.Caps.Supported
	if supported != nil && !*supported {
		r.State = "unsupported"
		return r, false
	}
	status := l.ATA.Test.Status.Value
	if status == nil {
		return r, false
	}
	if *status>>4 == 15 {
		r.State = "running"
		if left := int(*status&15) * 10; left <= 100 {
			r.Progress = new(100 - left)
		}
		return r, false
	}
	if *status>>4 > 8 {
		return r, false
	}
	if rows := l.Log.Standard.Table; len(rows) > 0 {
		row := rows[0]
		if row.Type.Value != nil {
			r.Kind = testKind(new(*row.Type.Value & 127))
		}
		if v := row.Status.Value; v != nil && row.Type.Value != nil {
			if *v>>4 == 15 {
				return r, false
			}
			if *v>>4 == *status>>4 {
				switch *v >> 4 {
				case 0:
					r.State = "passed"
				case 3, 4, 5, 6, 7, 8:
					r.State = "failed"
				}
			}
		}
	}
	return r, supported != nil
}

func selfCheck(t target, run func(...string) ([]byte, int), current func() bool) Result {
	read := func() (Result, bool) {
		b, exit := run("-j", "-H", "-A", "-c", "-l", "selftest")
		if exit < 0 {
			return Result{Code: "unknown"}, false
		}
		var log testLog
		if exit&3 != 0 || json.Unmarshal(b, &log) != nil {
			return Result{Code: "failed"}, false
		}
		result := log.reading(exit)
		if result.Code == "unsupported" {
			return result, false
		}
		report, idle := log.report(t.kind)
		// smartctl 的命令失败位不指明失败项目。保留当前运行证据，旧日志不能证明本次结果。
		if exit&4 != 0 {
			if result.Reading == nil {
				return result, false
			}
			if report.State != "running" && report.State != "unsupported" {
				report = &SelfTest{Kind: "unknown", State: "unknown"}
			}
			result.Reading.Test = report
			return result, false
		}
		if result.Reading == nil {
			if report.State == "unknown" && !idle {
				return result, false
			}
			result = Result{Code: "ok", Reading: &Reading{State: "unknown", At: time.Now().UnixMilli()}}
		}
		result.Reading.Test = report
		return result, idle
	}
	before, idle := read()
	if t.test == "" || before.Code != "ok" || before.Reading == nil {
		return before
	}
	if !idle {
		switch before.Reading.Test.State {
		case "running":
			before.Code = "busy"
		case "unsupported":
			before.Code = "unsupported"
		default:
			before.Code = "unknown"
		}
		return before
	}
	if !current() {
		return Result{Code: "changed"}
	}
	_, exit := run("-j", "-t", t.test)
	// 受理后只认新读到的运行状态，防止把上一条成功日志归给本次请求。
	after, _ := read()
	readOK := after.Code == "ok"
	after.Code = "unknown"
	if after.Reading == nil {
		return after
	}
	report := after.Reading.Test
	if report.State != "running" {
		after.Reading.Test = &SelfTest{State: "unknown", Kind: "unknown"}
	} else if readOK && exit >= 0 && exit&7 == 0 && (t.kind == "sat" || report.Kind == t.test) {
		after.Code = "started"
	}
	return after
}

func entries(b []byte, kind string) []entry {
	var l testLog
	if json.Unmarshal(b, &l) != nil {
		return nil
	}
	rows := []entry{}
	if kind == "nvme" {
		if l.NVMe.Table == nil {
			return nil
		}
		for _, r := range l.NVMe.Table {
			if r.Code.Value == nil || r.Result.Value == nil || r.Hours == nil {
				return nil
			}
			rows = append(rows, entry{uint64(*r.Code.Value), uint64(*r.Result.Value), *r.Hours})
		}
	} else {
		log := l.Log.Standard
		if log.Table == nil && (log.Count == nil || *log.Count != 0) {
			return nil
		}
		for _, r := range log.Table {
			if r.Type.Value == nil || r.Status.Value == nil || r.Hours == nil {
				return nil
			}
			rows = append(rows, entry{uint64(*r.Type.Value), uint64(*r.Status.Value), *r.Hours})
		}
	}
	return rows
}
