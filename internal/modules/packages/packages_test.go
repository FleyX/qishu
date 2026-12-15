package packages

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestPreviewScope(t *testing.T) {
	for _, r := range []Request{{"install", nil}, {"selected", nil}, {"all", []string{"apt:amd64"}}, {"selected", []string{"apt:amd64", "apt:amd64"}}, {"selected", []string{"--help"}}, {"selected", []string{"apt=2:amd64"}}} {
		if r.Valid() {
			t.Fatal(r)
		}
	}
	if !(Request{"selected", []string{"libstdc++6:amd64", "linux-image-6.12:arm64"}}).Valid() {
		t.Fatal("invalid package")
	}
}

// 仅在隔离来宾主动指定受控源场景时调用系统 APT。
func TestControlledRepository(t *testing.T) {
	mode := os.Getenv("QISHU_TEST_APT_FIXTURE")
	if mode != "demo" && mode != "broken" {
		t.Skip("需要隔离 Debian 13 测试源")
	}
	for _, r := range []Request{{"refresh", nil}, {"all", nil}, {"selected", []string{"demo-app:amd64"}}} {
		report, err := Preview(t.Context(), r)
		if mode == "broken" {
			if err == nil {
				t.Fatal("partial index accepted")
			}
			continue
		}
		if err != nil || len(report.Updates) != 2 {
			t.Fatal(report, err)
		}
		rows := map[string]Row{}
		for _, p := range report.Changes {
			rows[p.Name] = p
		}
		if r.Action == "refresh" {
			if len(rows) != 0 {
				t.Fatal(rows)
			}
			continue
		}
		if rows["demo-app:amd64"].Current != "1" || rows["demo-app:amd64"].Target != "2" || rows["demo-lib:amd64"].Current != "" || rows["demo-lib:amd64"].Target != "1" || rows["demo-held:amd64"].Held != (r.Action == "all") {
			t.Fatal(rows)
		}
	}
}

func TestOutputLimit(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	// 有效方案后持续输出空白，超限必须主动终止，不能接受前缀。
	cmd := exec.CommandContext(ctx, "sh", "-c", `printf '{"services":["demo"]}'; exec yes ' '`)
	r, err := runPreview(cmd)
	if !errors.Is(err, errOutputLimit) || ctx.Err() != nil || r.Services != nil || cmd.ProcessState == nil {
		t.Fatal(r, err, ctx.Err())
	}
	for _, body := range []string{`{"services":["demo"],"unknown":true}`, `{"services":["demo"]}`} {
		cmd = exec.CommandContext(ctx, "sh", "-c", `printf '%s' "$1"; exit "$2"`, "fixture", body, map[bool]string{true: "0", false: "1"}[strings.Contains(body, "unknown")])
		if r, err = runPreview(cmd); err == nil || r.Services != nil {
			t.Fatal(r, err)
		}
	}
}

func TestDpkgStatus(t *testing.T) {
	// 合成记录复用嵌入脚本，不加载系统 APT。
	source, _, _ := strings.Cut(script, "print(json.dumps")
	source = strings.ReplaceAll(source, "import apt_pkg", "")
	source = strings.ReplaceAll(source, "import apt", "")
	cmd := exec.CommandContext(t.Context(), "python3", "-I", "-B", "-c", source+`
check_status([{"Status": s} for s in ("hold ok installed", "deinstall ok config-files")])
for status in ("install ok half-configured", "install ok unpacked", "install reinstreq installed", "install ok triggers-pending"):
    try:
        check_status([{"Status":"install ok installed"}, {"Status":status}])
    except RuntimeError:
        continue
    raise AssertionError(status)
`)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(string(out), err)
	}
}
