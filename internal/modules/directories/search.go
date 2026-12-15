package directories

import (
	"context"
	"io"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

type SearchFilter struct {
	Name    string `json:"name,omitempty"`
	Kind    string `json:"kind,omitempty"`
	MinSize *int64 `json:"minSize,omitempty"`
	MaxSize *int64 `json:"maxSize,omitempty"`
	From    *int64 `json:"from,omitempty"`
	Until   *int64 `json:"until,omitempty"`
}

func (f *SearchFilter) valid() bool {
	if f == nil || !fileNameOK(f.Name) || len(f.Name) > 255 || strings.ContainsAny(f.Name, "/\x00") {
		return false
	}
	switch f.Kind {
	case "", "file", "directory", "link", "special":
	default:
		return false
	}
	return (f.MinSize == nil || *f.MinSize >= 0) && (f.MaxSize == nil || *f.MaxSize >= 0) &&
		(f.MinSize == nil || f.MaxSize == nil || *f.MinSize <= *f.MaxSize) &&
		(f.From == nil || f.Until == nil || *f.From <= *f.Until)
}

func (f *SearchFilter) matches(e Entry) bool {
	return (f.Kind == "" || f.Kind == e.Kind) && (f.MinSize == nil || e.Size >= *f.MinSize) && (f.MaxSize == nil || e.Size <= *f.MaxSize) &&
		(f.From == nil || e.Modified >= *f.From) && (f.Until == nil || e.Modified <= *f.Until) &&
		strings.Contains(strings.ToLower(e.Name), strings.ToLower(f.Name))
}

func (m *Manager) search(ctx context.Context, q Request) Result {
	stale := Result{Code: "stale"}
	start, _ := m.openBrowse(ctx, q)
	if start == nil {
		return stale
	}
	defer start.Close()
	root := int(start.Fd())
	result := Result{Code: "ok"}
	// 预留 JSON 转义和属性空间，避免长路径撑破 Helper 帧。
	budget := 96 << 10
	var walk func(*os.File, string, int) bool
	walk = func(dir *os.File, prefix string, depth int) bool {
		if depth > 128 {
			return false
		}
		for ctx.Err() == nil && !result.More {
			names, err := dir.Readdirnames(64)
			if err == io.EOF {
				return true
			}
			if err != nil {
				return false
			}
			for _, name := range names {
				if ctx.Err() != nil {
					return false
				}
				path := prefix + name
				relative := path
				if q.Relative != "" {
					relative = q.Relative + "/" + path
				}
				if !fileNameOK(name) || !dataPath(q.Path+"/"+relative) {
					continue
				}
				// 始终从固定的起点解析，避免从已被移走的子目录打开后代。
				item, err := q.entry(root, path, relative)
				if err == unix.EXDEV {
					continue
				}
				if err != nil {
					return false
				}
				item.Name = name
				if q.Filter.matches(item) {
					budget -= len(path)
					if len(result.Entries) == 100 || budget < 0 {
						result.More = true
						break
					}
					item.Name = path
					result.Entries = append(result.Entries, item)
				}
				if ctx.Err() != nil {
					return false
				}
				if item.Kind != "directory" {
					continue
				}
				fd, err := unix.Openat2(root, path, &unix.OpenHow{Flags: flags, Resolve: confined})
				if err != nil {
					return false
				}
				child := os.NewFile(uintptr(fd), path)
				var st unix.Stat_t
				ok := unix.Fstat(fd, &st) == nil && childIdentity(q, relative, st) == item.Identity && walk(child, path+"/", depth+1)
				child.Close()
				if !ok || ctx.Err() != nil {
					return false
				}
				after, err := q.entry(root, path, relative)
				if err != nil || after.Identity != item.Identity {
					return false
				}
				if result.More {
					break
				}
			}
		}
		return ctx.Err() == nil
	}
	if !walk(start, "", 0) || ctx.Err() != nil {
		return stale
	}
	again, _ := m.openBrowse(ctx, q)
	if again == nil {
		return stale
	}
	defer again.Close()
	for i, item := range result.Entries {
		if ctx.Err() != nil {
			return stale
		}
		relative := item.Name
		if q.Relative != "" {
			relative = q.Relative + "/" + relative
		}
		current, err := q.entry(int(again.Fd()), item.Name, relative)
		if err != nil || current != item {
			return stale
		}
		result.Entries[i].Identity = ""
	}
	return result
}
