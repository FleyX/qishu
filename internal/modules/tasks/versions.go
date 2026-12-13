package tasks

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
)

// 将索引写入现有 timer 元数据，交换和回滚双单元时一起恢复。旧格式只认现行脚本。
var versionPattern = regexp.MustCompile("^[rn][0-9a-f]{64}$")

func versions(d Draft) []string {
	if d.History != "" {
		return strings.Split(d.History, ",")
	}
	if d.Script != "" {
		return []string{versionID(d)}
	}
	return nil
}
func versionID(d Draft) string {
	if d.User == "root" {
		return "r" + hash(d.Script)
	}
	return "n" + hash(d.Script)
}
func validHistory(d Draft) bool {
	if d.Retain == 0 {
		return d.History == ""
	}
	ids := versions(d)
	if d.Retain < 1 || d.Retain > 100 || len(ids) > d.Retain {
		return false
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if !versionPattern.MatchString(id) || seen[id[1:]] {
			return false
		}
		seen[id[1:]] = true
	}
	return d.Script == "" || d.History != "" && ids[0][1:] == hash(d.Script) && (d.User != "root" || ids[0][0] == 'r')
}
func indexVersions(d *Draft, old Draft) []string {
	if d.Retain == 0 {
		d.Retain = old.Retain
		if d.Retain == 0 {
			d.Retain = 20
		}
	}
	var ids, expired []string
	if d.Script != "" {
		ids = append(ids, versionID(*d))
	}
	for _, id := range versions(old) {
		if d.Script != "" && id[1:] == ids[0][1:] {
			// 同内容曾以 root 使用，降权后仍保留恢复保护。
			if id[0] == 'r' {
				ids[0] = id
			}
			continue
		}
		if len(ids) < d.Retain {
			ids = append(ids, id)
		} else {
			expired = append(expired, id)
		}
	}
	d.History = strings.Join(ids, ",")
	return expired
}
func versionPath(name, id string) string { return scripts + "/" + name + "-" + id[1:] + ".sh" }
func selected(d Draft, id string) (string, bool) {
	if !versionPattern.MatchString(id) || !slices.Contains(versions(d), id) {
		return "", false
	}
	body, ok := readFile(versionPath(d.Name, id))
	return body, ok && hash(body) == id[1:]
}
func authorized(q Request, old Draft) bool {
	if q.AuthorizedTarget == q.Draft.Name && q.Draft.Name != "" {
		return true
	}
	if old.User == "root" || q.Draft.User == "root" || strings.HasPrefix(q.Version, "r") {
		return false
	}
	// 直接提交历史内容也不能绕开 root 版本恢复复核。
	return q.Draft.Script == "" || q.Draft.Script == old.Script || !slices.Contains(versions(old), "r"+hash(q.Draft.Script))
}

func scriptIdentity(d Draft) string {
	var b strings.Builder
	if d.Reference != "" {
		b.WriteString(fileIdentity(d.Reference))
	}
	if trusted(scripts) {
		for _, id := range versions(d) {
			b.WriteString(id)
			b.WriteString(fileIdentity(versionPath(d.Name, id)))
		}
	}
	return b.String()
}

// 内容相同的替换也会改变编辑基线，目录不计时间以免其他任务写入造成冲突。
func fileIdentity(path string) string {
	var b strings.Builder
	for p := path; p != "/"; p = filepath.Dir(p) {
		st, err := os.Lstat(p)
		if err != nil {
			return ""
		}
		stat := st.Sys().(*syscall.Stat_t)
		fmt.Fprintf(&b, "/%d:%d:%d", stat.Dev, stat.Ino, st.Mode())
		if p == path {
			fmt.Fprint(&b, stat.Ctim)
		}
	}
	return b.String()
}

func unchanged(path, body string, staged os.FileInfo) bool {
	data, ok := readFile(path)
	if !ok || data != body {
		return false
	}
	return sameVersionFile(path, staged)
}

func sameVersionFile(path string, staged os.FileInfo) bool {
	current, err := os.Lstat(path)
	return err == nil && os.SameFile(current, staged) && current.Mode() == staged.Mode() &&
		current.Sys().(*syscall.Stat_t).Ctim == staged.Sys().(*syscall.Stat_t).Ctim
}
