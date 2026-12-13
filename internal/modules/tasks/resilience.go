package tasks

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func (d Draft) validPolicy() bool {
	return d.Timeout >= 0 && d.Timeout <= 86400 && d.Retries >= 0 && d.Retries <= 10 &&
		d.Interval >= 0 && d.Interval <= 86400 && (d.Retries == 0 || d.Interval > 0) &&
		(d.Success == "" || ValidName.MatchString(d.Success) && d.Success != d.Name)
}

const postStart = "/usr/bin/systemctl --no-block --job-mode=fail start "

// 仅配置成功依赖时也要隔离主进程，避免脚本捕获 TERM 后返回成功。
// 保持同一个 oneshot 主进程直到所有尝试结束，等待期间也不接受并发执行。
// : 禁止 systemd 展开 shell 变量。脚本路径只作为位置参数传递。
func (d Draft) attemptLoop() string {
	if d.Timeout == 0 && d.Retries == 0 && d.Success == "" {
		return ""
	}
	command := `/bin/sh "$1"`
	if d.Timeout != 0 {
		command = fmt.Sprintf("/usr/bin/timeout --verbose --kill-after=2s %ds ", d.Timeout) + command
	}
	return fmt.Sprintf(`i=1; while :; do echo "attempt $i"; %s; rc=$?; echo "exit $rc"; if [ "$rc" = 0 ] || [ "$i" -gt %d ]; then exit "$rc"; fi; /usr/bin/sleep %d || exit 1; i=$((i+1)); done`, command, d.Retries, d.Interval)
}

func (d Draft) commands(path string) string {
	start := "/bin/sh " + path
	if loop := d.attemptLoop(); loop != "" {
		start = ":/bin/sh -c '" + loop + "' sh " + path
	}
	result := "ExecStart=" + start + "\n"
	// oneshot 正常退出才进入此阶段。只允许固定程序及已验证的同身份受管服务。
	if d.Success != "" {
		result += "ExecStartPost=+" + postStart + Draft{Name: d.Success}.service() + "\n"
	}
	return result
}

func (d Draft) loaded(s map[string]string, script string) bool {
	start := "path=/bin/sh ; argv[]=/bin/sh " + script + " ;"
	if loop := d.attemptLoop(); loop != "" {
		start = "path=/bin/sh ; argv[]=/bin/sh -c " + loop + " sh " + script + " ;"
	}
	if !strings.Contains(s["ExecStart"], start) {
		return false
	}
	if d.Success == "" {
		return s["ExecStartPost"] == ""
	}
	return strings.Contains(s["ExecStartPost"], "argv[]="+postStart+Draft{Name: d.Success}.service()+" ;")
}

// 反向从服务查找，定时器丢失时也不能把被引用的名字重新分配给 root。
func upstream(d Draft, dir string, read func(string) (string, bool)) ([]string, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, false
	}
	var names []string
	complete := true
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".service")
		if !ok || !ValidName.MatchString(name+".timer") {
			continue
		}
		body, ok := read(filepath.Join(dir, entry.Name()))
		if !ok {
			complete = false
			continue
		}
		if strings.Contains(body, "ExecStartPost=+"+postStart+d.service()+"\n") {
			names = append(names, name+".timer")
		}
	}
	return names, complete
}

func validChain(d Draft, lookup func(string) (Draft, bool), sourceOff func(string) bool) bool {
	seen := map[string]bool{d.Name: true}
	for name := d.Success; name != ""; {
		if seen[name] {
			return false
		}
		seen[name] = true
		next, ok := lookup(name)
		if !ok || next.User != d.User || next.Name != name {
			return false
		}
		// 成功依赖直接启动服务，回退遗留的任务也必须先核实原调度。
		if next.Source != "" && !sourceOff(next.Source) {
			return false
		}
		name = next.Success
	}
	return true
}

func canLink(ctx context.Context, d, old Draft, users map[string]string) bool {
	if !d.validPolicy() {
		return false
	}
	if old.User != d.User {
		if parents, ok := upstream(d, units, readFile); !ok || len(parents) != 0 {
			return false
		}
	}
	return validChain(d, func(name string) (Draft, bool) {
		next, issue := readDraft(name, users)
		if issue != "" || ctx.Err() != nil {
			return Draft{}, false
		}
		c, _ := inspect(ctx, next)
		return next, c != nil && len(c.Dependencies) == 0
	}, func(source string) bool {
		return originalOff(ctx, source)
	})
}
