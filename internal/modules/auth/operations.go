package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"qishu/internal/database/schema"
	"qishu/internal/modules/directories"
	"qishu/internal/modules/environment"
)

var (
	CannotCancel = errors.New("操作已停止或正在取消")
	ScanBusy     = errors.New("已有环境扫描")
)

type Operation struct {
	Summary   *directories.Summary `json:"summary,omitempty"`
	ID        string               `json:"id"`
	Status    string               `json:"status"`
	Progress  int64                `json:"progress"`
	Result    string               `json:"result"`
	UpdatedAt int64                `json:"updatedAt"`
}

// 提交、取消和发布共用同一把锁，采集期间释放锁与数据库连接。
type scanState struct {
	permissions *permissionJob
	mu          sync.Mutex
	id          string
	stop        context.CancelFunc
	done        chan struct{}
	closed      bool
	revision    atomic.Uint64
	published   atomic.Uint64
}

func (s *Service) Revisions() (uint64, uint64) {
	return s.scans.revision.Load(), s.scans.published.Load()
}

func (s *Service) RecoverScans(ctx context.Context) error {
	if err := schema.New(s.db).RecoverPermissions(ctx, s.now().UnixMilli()); err != nil {
		return err
	}
	return schema.New(s.db).RecoverOperations(ctx, s.now().UnixMilli())
}

func (s *Service) StopScans() {
	s.packages.close()
	st := &s.scans
	st.mu.Lock()
	st.closed = true
	done := st.done
	job := st.permissions
	if job != nil {
		job.cancel()
	}
	if st.stop != nil {
		st.stop()
	}
	st.mu.Unlock()
	if job != nil {
		<-job.done
	}
	if done != nil {
		<-done
	}
}

// 自动补取与订阅只核验，不更新空闲时间。
func (s *Service) Observe(ctx context.Context, token string, admin bool) (Identity, error) {
	// 等待数据库连接的时间也计入会话期限。
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return Identity{}, err
	}
	defer conn.Close()
	a, err := schema.New(conn).SessionAccount(ctx, schema.SessionAccountParams{Digest: digest(token), NowNs: s.now().UnixNano()})
	if errors.Is(err, sql.ErrNoRows) {
		return Identity{}, Unauthorized
	}
	if err != nil {
		return Identity{}, err
	}
	if admin && a.Role != "admin" {
		return Identity{}, Forbidden
	}
	return Identity{a.Username, a.Role}, nil
}

func (s *Service) Operations(ctx context.Context, token, before string) (out []Operation, err error) {
	out = []Operation{}
	err = s.adminTx(ctx, token, event{"?", "operations", "-"}, false, func(q *schema.Queries) error {
		rows, err := q.ListScans(ctx, before)
		for _, r := range rows {
			if r.Kind == "permissions" {
				var report directories.Summary
				if err := json.Unmarshal([]byte(r.Result), &report); err != nil {
					return err
				}
				if r.Status == "unknown" && report.Unknown == 0 && report.Stop == "" && report.Remaining > 0 {
					report.Remaining--
					report.Unknown++
				}
				out = append(out, Operation{&report, r.ID, r.Status, r.Progress, "permissions", r.UpdatedAt})
				continue
			}
			result := r.Result
			switch result {
			case "ok":
				result = "published"
			case "pending", "published", "degraded", "stopped", "scan_failed", "interrupted", "unknown":
			default:
				result = "unknown"
			}
			out = append(out, Operation{nil, r.ID, r.Status, r.Progress, result, r.UpdatedAt})
		}
		return err
	})
	return out, err
}

type Scan func(context.Context, bool, *environment.Rescan) (environment.Snapshot, error)

func (s *Service) Submit(ctx context.Context, token string, scan Scan) (string, error) {
	st := &s.scans
	st.mu.Lock()
	defer st.mu.Unlock()
	id := rand.Text()
	err := s.adminTx(ctx, token, event{"?", "submit_scan", "environment"}, true, func(q *schema.Queries) error {
		if st.closed || st.stop != nil {
			return ScanBusy
		}
		return q.StartScan(ctx, schema.StartScanParams{ID: id, UpdatedAt: s.now().UnixMilli()})
	})
	if err != nil {
		return "", err
	}
	work, stop := context.WithTimeout(context.Background(), 6*time.Second)
	st.id, st.stop, st.done = id, stop, make(chan struct{})
	st.revision.Add(1)
	go s.runScan(work, token, id, scan)
	return id, nil
}

func (s *Service) transition(ctx context.Context, q *schema.Queries, id, previous, status, result string, progress int64) error {
	n, err := q.UpdateScan(ctx, schema.UpdateScanParams{ID: id, Previous: previous, Status: status, Result: result, Progress: progress, UpdatedAt: s.now().UnixMilli()})
	if err != nil {
		return err
	}
	if n != 1 {
		return CannotCancel
	}
	return nil
}

func (s *Service) CancelScan(ctx context.Context, token, id string) error {
	st := &s.scans
	st.mu.Lock()
	defer st.mu.Unlock()
	if job := st.permissions; job != nil && job.id == id {
		err := s.adminTx(ctx, token, event{"?", "cancel_permissions", id}, true, func(q *schema.Queries) error {
			if job.ctx.Err() != nil {
				return CannotCancel
			}
			return job.save(ctx, q, s.now(), "cancelling")
		})
		if err == nil {
			job.cancel()
			st.revision.Add(1)
		}
		return err
	}
	err := s.adminTx(ctx, token, event{"?", "cancel_scan", "environment"}, true, func(q *schema.Queries) error {
		status, err := q.ScanStatus(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return Missing
		}
		if err != nil {
			return err
		}
		if st.id != id || status != "running" {
			return CannotCancel
		}
		return s.transition(ctx, q, id, "running", "cancelling", "pending", 0)
	})
	if err == nil {
		st.stop()
		st.revision.Add(1)
	}
	return err
}

func (s *Service) runScan(ctx context.Context, token, id string, scan Scan) {
	st := &s.scans
	_, err := scan(ctx, true, &environment.Rescan{
		Collected: func() error {
			if err := s.transition(ctx, schema.New(s.db), id, "running", "running", "pending", 50); err != nil {
				return err
			}
			st.revision.Add(1)
			return nil
		},
		Publish: func(v environment.Snapshot) error {
			st.mu.Lock()
			defer st.mu.Unlock()
			if err := ctx.Err(); err != nil {
				return err
			}
			result := "published"
			for _, row := range v.Software {
				if row.State == "broken" || row.State == "unknown" {
					result = "degraded"
				}
			}
			for _, r := range v.Resources {
				if (r.Name != "rclone" && r.Count == nil) || r.State == "unavailable" || v.Helper != nil && !*v.Helper {
					result = "degraded"
				}
			}
			return s.adminTx(ctx, token, event{"?", "rescan", "environment"}, false, func(q *schema.Queries) error {
				return s.transition(ctx, q, id, "running", "done", result, 100)
			})
		}})
	st.mu.Lock()
	defer st.mu.Unlock()
	defer close(st.done)
	st.stop()
	st.stop = nil
	st.id = ""
	if err != nil {
		finish, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		q := schema.New(s.db)
		previous, status, result := "running", "failed", "scan_failed"
		if st.closed {
			status, result = "interrupted", "interrupted"
		}
		if current, _ := q.ScanStatus(finish, id); current == "cancelling" {
			previous, status, result = current, "cancelled", "stopped"
		}
		if err = s.transition(finish, q, id, previous, status, result, 0); err != nil {
			slog.Error("scan state unavailable", "id", id)
		}
	}
	// 复扫失败也要通知订阅者重新读取旧快照的失效标记。
	st.published.Add(1)
	st.revision.Add(1)
}
