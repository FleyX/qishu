package app

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"qishu/internal/config"
	"qishu/internal/database"
	"qishu/internal/modules/auth"
	"qishu/internal/modules/backup"
	"strconv"
	"syscall"
	"time"
)

func ScheduledBackup(ctx context.Context, c config.Config) error {
	if config.CheckStateDir(c.DataDir) != nil {
		return config.Recovery
	}
	service, err := lockState(c.DataDir, "web.lock", syscall.LOCK_SH)
	if err != nil {
		return err
	}
	defer service.Close()
	if !currentConfig(c) {
		return config.Conflict
	}
	state, err := backup.Lock(c.DataDir)
	if err != nil {
		return err
	}
	defer state.Close()
	db, err := database.OpenExisting(ctx, c.DataDir)
	if err != nil {
		return errors.New("无法安全打开备份源")
	}
	defer db.Close()
	keep, err := strconv.Atoi(os.Getenv("QISHU_BACKUP_KEEP"))
	if err == nil {
		err = backup.Schedule(ctx, c, db, os.Getenv("QISHU_BACKUP_DIR"), keep)
	}
	if err != nil {
		notice, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if auth.New(db, c).Notify(notice, "admin", "backup_schedule_failed") != nil {
			slog.Error("backup notification failed")
		}
		return errors.New("定时面板备份或保留处理失败，请核对配置、空间和副本")
	}
	slog.Info("scheduled backup completed")
	return nil
}
