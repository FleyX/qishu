//go:build !embedded

package web

import "io/fs"

// 开发时由 Vite 提供页面，不依赖已有构建产物。
func Assets() fs.FS { return nil }
