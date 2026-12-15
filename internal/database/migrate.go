package database

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"qishu/internal/database/schema"
)

func migrate(ctx context.Context, db *sql.DB, f *os.File, empty bool, steps []string) error {
	// 独占事务覆盖检查、备份和全部版本，禁止其他连接在备份后插入写操作。
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return errors.New("数据库无法独占打开，请检查文件、权限和占用")
	}
	defer tx.Rollback()
	var version int
	var pending string
	if !empty {
		version, err = inspect(ctx, tx)
		if err != nil {
			return err
		}
		if version == len(steps) {
			return tx.Commit()
		}
		pending, err = backup(ctx, f, version)
		if err != nil {
			return errors.New("升级前备份或核验失败，未执行迁移")
		}
	}
	queries := schema.New(tx)
	for i := version; i < len(steps); i++ {
		if _, err = tx.ExecContext(ctx, steps[i]); err == nil {
			err = queries.RecordVersion(ctx, int64(i+1))
		}
		if err != nil {
			if tx.Rollback() == nil && pending != "" && confirmed(ctx, f, pending, version) {
				if finish(pending, ".rolled-back") == nil {
					return fmt.Errorf("迁移至 v%d 失败，已核验回滚至 v%d", i+1, version)
				}
			}
			return fmt.Errorf("迁移至 v%d 失败，无法确认恢复", i+1)
		}
	}
	if v, err := inspect(ctx, tx); err != nil || v != len(steps) {
		return errors.New("迁移结构核验失败")
	}
	if tx.Commit() != nil {
		return errors.New("无法确认迁移提交结果")
	}
	if v, err := inspect(ctx, db); err != nil || v != len(steps) {
		return errors.New("迁移提交后核验失败")
	}
	if pending != "" {
		return finish(pending, ".bak")
	}
	return nil
}

func backup(ctx context.Context, f *os.File, v int) (string, error) {
	// 只支持 DELETE 日志模式。独占事务尚未写入，此时主文件包含完整的已提交数据。
	dir := filepath.Dir(f.Name())
	dest, err := os.CreateTemp(dir, fmt.Sprintf("qishu.db.v%d.*.pending", v))
	if err != nil {
		return "", err
	}
	_, err = io.Copy(dest, f)
	if err == nil {
		err = dest.Sync()
	}
	if closeErr := dest.Close(); err != nil || closeErr != nil {
		return "", errors.New("备份写入失败")
	}
	parent, err := os.Open(dir)
	if err != nil {
		return "", err
	}
	defer parent.Close()
	if parent.Sync() != nil || !confirmed(ctx, f, dest.Name(), v) {
		return "", errors.New("备份核验失败")
	}
	return dest.Name(), nil
}

func confirmed(ctx context.Context, f *os.File, path string, v int) bool {
	version, err := verify(ctx, path)
	if err != nil || version != v {
		return false
	}
	copyFile, err := os.Open(path)
	if err != nil {
		return false
	}
	defer copyFile.Close()
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return false
	}
	a, b := sha256.New(), sha256.New()
	_, err = io.Copy(a, f)
	if err != nil {
		return false
	}
	_, err = io.Copy(b, copyFile)
	return err == nil && bytes.Equal(a.Sum(nil), b.Sum(nil))
}

func finish(path, suffix string) error {
	target := strings.TrimSuffix(path, ".pending") + suffix
	if os.Link(path, target) != nil || os.Remove(path) != nil {
		return errors.New("无法标记升级备份结果")
	}
	return nil
}

// CheckMigrationCopy 仅认可与迁移文件名版本一致的完整面板库。
func CheckMigrationCopy(ctx context.Context, path, version string) bool {
	v, err := verify(ctx, path)
	return err == nil && fmt.Sprint(v) == version
}
