package disks

import (
	"strings"
	"time"
)

type PowerSample struct {
	Mode string `json:"mode"`
	At   int64  `json:"at"`
}

// Debian 13 的 smartctl 7.4 不输出结构化电源字段。只认固定 C 语言输出与对应退出码。
// 单独指定 -n，不读取 IDENTIFY 或 SMART 属性，不根据内核运行时状态推测。
func devicePower(kind string, run func(...string) ([]byte, int)) string {
	if kind != "sat" {
		return "unsupported"
	}
	b, status := run("-n", "idle,3,5")
	switch status {
	case 0, 3, 5:
	default:
		return "failed"
	}
	for line := range strings.Lines(string(b)) {
		line = strings.TrimSpace(line)
		switch status {
		case 0:
			if line == "Device is in ACTIVE or IDLE mode" {
				return "activeOrIdle"
			}
		case 3:
			switch line {
			case "Device is in STANDBY mode, exit(3)", "Device is in STANDBY_Y mode, exit(3)":
				return "standby"
			case "Device is in SLEEP mode, exit(3)":
				return "sleep"
			case "Device is in IDLE mode, exit(3)", "Device is in IDLE_A mode, exit(3)", "Device is in IDLE_B mode, exit(3)", "Device is in IDLE_C mode, exit(3)":
				return "idle"
			}
		case 5:
			if line == "CHECK POWER MODE not implemented, exit(5)" {
				return "unsupported"
			}
		}
	}
	return "unknown"
}

func sampleSMART(t target, run func(...string) ([]byte, int), current func() bool) Result {
	if t.test != "" {
		return selfCheck(t, run, current)
	}
	power := PowerSample{Mode: devicePower(t.kind, run), At: time.Now().UnixMilli()}
	if !current() {
		return Result{Code: "changed"}
	}
	result := selfCheck(t, run, current)
	result.Power = &power
	return result
}
