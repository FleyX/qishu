package services

import (
	"context"
	"regexp"
	"strings"
)

// 只读采样允许 systemd 转义名，不放宽 Helper 操作白名单。
var alertName = regexp.MustCompile(`^([a-zA-Z0-9_.:@-]|\\x[0-9a-fA-F]{2})+\.service$`)

func AlertName(name string) bool {
	return len(name) <= 255 && alertName.MatchString(name) && !strings.HasSuffix(name, "@.service")
}

type State string
type Observation struct {
	State     State
	StopStamp string
}

const (
	Failed  State = "failed"
	Stopped State = "stopped"
	Healthy State = "healthy"
)

// 未出现在失败清单中不能证明恢复，关注和未解除的异常另查原生属性。
func Observe(ctx context.Context, targets []string) (map[string]Observation, error) {
	raw, err := systemctl(ctx, "list-units", "--all", "--type=service", "--state=failed")
	if err != nil {
		return nil, err
	}
	out := map[string]Observation{}
	for _, line := range strings.Split(raw, "\n") {
		f := strings.Fields(line)
		if len(f) >= 4 && f[2] == "failed" && AlertName(f[0]) {
			out[f[0]] = Observation{State: Failed}
		}
	}
	for len(targets) > 0 {
		n := min(len(targets), 128)
		args := []string{"show", "--all", "--property=Id,LoadState,ActiveState,SubState,Type,Result,ExecMainCode,ExecMainStatus,StateChangeTimestampMonotonic", "--"}
		for _, name := range targets[:n] {
			if AlertName(name) && out[name].State == "" {
				args = append(args, name)
			}
		}
		targets = targets[n:]
		if len(args) == 4 {
			continue
		}
		raw, err = systemctl(ctx, args...)
		if err != nil {
			return out, err
		}
		parseObservations(raw, out)
	}
	return out, nil
}

func parseObservations(raw string, out map[string]Observation) {
	for _, block := range strings.Split(raw, "\n\n") {
		p := map[string]string{}
		for _, line := range strings.Split(block, "\n") {
			if k, v, ok := strings.Cut(line, "="); ok {
				p[k] = v
			}
		}
		name := p["Id"]
		if !AlertName(name) || p["LoadState"] != "loaded" || out[name].State == Failed {
			continue
		}
		switch p["ActiveState"] {
		case "failed":
			out[name] = Observation{State: Failed}
		case "active":
			if p["SubState"] == "running" || p["Type"] == "oneshot" && p["SubState"] == "exited" && p["Result"] == "success" {
				out[name] = Observation{State: Healthy}
			}
		case "inactive":
			if p["SubState"] != "dead" {
				continue
			}
			if p["Type"] == "oneshot" {
				// 清除失败标记也可能令 Result 变为 success，必须核实实际退出。
				if p["Result"] == "success" && p["ExecMainCode"] == "1" && p["ExecMainStatus"] == "0" {
					out[name] = Observation{State: Healthy}
				}
			} else if p["Type"] != "" {
				out[name] = Observation{State: Stopped, StopStamp: p["StateChangeTimestampMonotonic"]}
			}
		}
	}
}
