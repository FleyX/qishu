package monitor

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"os"
	"qishu/internal/database"
	"time"
)

const day int64 = 86400000
const metricsSchema = "CREATE TABLE samples (mode TEXT NOT NULL, at INTEGER NOT NULL, step INTEGER NOT NULL, bucket INTEGER NOT NULL, point BLOB NOT NULL, PRIMARY KEY(mode,at), UNIQUE(step,bucket,mode))"

var unavailable = errors.New("history unavailable")

// 只接受本模块创建的结构，不修复或覆盖异常文件。
func openHistory(ctx context.Context, dir string) (*sql.DB, error) {
	db, fresh, err := database.OpenMetrics(dir)
	if err != nil {
		return nil, err
	}
	if fresh {
		_, err = db.ExecContext(ctx, metricsSchema)
	} else {
		var stmt string
		err = db.QueryRowContext(ctx, "SELECT coalesce(group_concat(sql),'') FROM sqlite_schema WHERE sql IS NOT NULL").Scan(&stmt)
		if stmt != metricsSchema {
			err = unavailable
		}
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// 启动采样前绑定。退出时等待最后一批写完再关闭连接。
func (s *Sampler) StartHistory(dir string) func() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	db, err := openHistory(ctx, dir)
	if err != nil {
		slog.Error("history unavailable", "operation", "open_metrics")
		s.failed = true
		return func() {}
	}
	s.db = db
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				s.flush(time.Now().UnixMilli())
				return
			case <-ticker.C:
				s.flush(time.Now().UnixMilli())
			}
		}
	}()
	return func() { close(stop); <-done; db.Close() }
}

func (s *Sampler) flush(now int64) {
	// 仅与策略切换串行，实时读取不等待磁盘。
	s.flushMu.Lock()
	defer s.flushMu.Unlock()
	s.mu.Lock()
	batch, p := s.pending, s.policy
	s.pending = nil
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := s.persist(ctx, batch, p, now)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil && !s.failed {
		slog.Error("history unavailable", "operation", "flush_metrics")
	}
	s.failed = err != nil
	if err != nil {
		s.pending = append(batch, s.pending...)
		if len(s.pending) > 180 {
			s.pending = s.pending[len(s.pending)-180:]
		}
	}
}

func (s *Sampler) persist(ctx context.Context, batch []Point, p Policy, now int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, v := range batch {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO samples VALUES(?,?,5000,?,?) ON CONFLICT DO NOTHING", s.mode, v.At, v.At/5000, b); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM samples WHERE mode=? AND at<?", s.mode, now-p.Days*day); err != nil {
		return err
	}
	// 按 UTC 桶保留一条原始观测，已有代表点时只删除同桶冗余样本。
	for _, t := range []struct{ age, from, to int64 }{
		{day / 24, 5000, 60000}, {day, 60000, 300000}, {7 * day, 300000, 900000}, {30 * day, 900000, 3600000},
	} {
		cutoff := now - t.age
		if _, err = tx.ExecContext(ctx, "UPDATE OR IGNORE samples SET step=?,bucket=at/? WHERE mode=? AND step=? AND bucket<=? AND at<?", t.to, t.to, s.mode, t.from, cutoff/t.from, cutoff); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM samples WHERE mode=? AND step=? AND bucket<=? AND at<?", s.mode, t.from, cutoff/t.from, cutoff); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type Historical struct {
	Point
	Step int64 `json:"step"`
}

func (s *Sampler) History(ctx context.Context, from, to int64) ([]Historical, error) {
	if s.db == nil {
		return nil, unavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	rows, err := s.db.QueryContext(ctx, "SELECT step,point FROM samples WHERE mode=? AND at BETWEEN ? AND ? ORDER BY at", s.mode, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Historical{}
	for rows.Next() {
		var v Historical
		var b []byte
		if err = rows.Scan(&v.Step, &b); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &v.Point); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// Snapshot 只包含已经提交的采样。
func (s *Sampler) Snapshot(ctx context.Context, dir string) (*os.File, error) {
	s.flushMu.Lock()
	defer s.flushMu.Unlock()
	s.mu.Lock()
	failed := s.failed
	s.mu.Unlock()
	if s.db == nil || failed {
		return nil, unavailable
	}
	return database.Snapshot(ctx, s.db, dir, metricsSchema)
}

// CheckHistory 校验暂存历史库，不启动采样或清理。
func CheckHistory(ctx context.Context, dir string) error {
	db, err := openHistory(ctx, dir)
	if err != nil {
		return err
	}
	defer db.Close()
	var ok string
	if db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&ok) != nil || ok != "ok" {
		return unavailable
	}
	return nil
}
