package directories

import (
	"context"
	"fmt"
	"golang.org/x/sys/unix"
	"path/filepath"
)

// ExportProof 的结果只用于 Helper 内部比对。导出按路径重载，普通用户不能替换任一祖先的目录项。
func ExportProof(ctx context.Context, path string) (string, error) {
	q := Request{Path: path, Action: "inspect"}
	if !q.Valid() {
		return "", unix.EPERM
	}
	for parent := filepath.Dir(path); ; parent = filepath.Dir(parent) {
		fd, e := openDirectory(parent)
		if e != nil {
			return "", unix.EPERM
		}
		var st unix.Stat_t
		e = unix.Fstat(fd, &st)
		unix.Close(fd)
		if e != nil || st.Uid != 0 || st.Mode&0022 != 0 {
			return "", unix.EPERM
		}
		if parent == "/" {
			break
		}
	}
	fd, n, c := openTarget(ctx, q)
	if fd < 0 {
		return "", unix.EPERM
	}
	defer unix.Close(fd)
	if c != "ok" {
		return "", unix.EPERM
	}
	return fmt.Sprintf("%#v", n), nil
}
