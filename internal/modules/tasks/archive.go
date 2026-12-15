package tasks

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"qishu/internal/database/schema"
)

type Archive struct {
	ReplicaFailures func(context.Context) ([]Evidence, error)
	DB              *sql.DB
	Days            int
	Read            func(context.Context, string, string) (Evidence, error)
	Now             func() time.Time
}
type History struct {
	Items   []Run `json:"items"`
	Partial bool  `json:"partial"`
}
type Logs struct {
	State string `json:"state"`
	Lines []Line `json:"lines"`
}

func (a Archive) Cutoff() int64 {
	days := a.Days
	if days == 0 {
		days = 90
	}
	return a.Now().Add(-time.Duration(days) * 24 * time.Hour).UnixMilli()
}
func (a Archive) save(ctx context.Context, timer string, e Evidence) error {
	return a.saveBatch(ctx, timer, []Evidence{e})
}

func (a Archive) saveBatch(ctx context.Context, timer string, batch []Evidence) error {
	if len(batch) == 0 || len(batch) == 1 && len(batch[0].Runs) == 0 {
		return nil
	}
	tx, err := a.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := schema.New(tx)
	cutoff := a.Cutoff()
	for _, e := range batch {
		for _, r := range e.Runs {
			if max(r.Start, r.End) < cutoff {
				continue
			}
			row := schema.SaveRunParams{Timer: timer, Service: e.Service, Invocation: r.ID, Started: r.Start, Ended: r.End, Result: r.Result}
			if r.Exit != nil {
				row.ExitCode = sql.NullInt64{Int64: *r.Exit, Valid: true}
			}
			if err = q.SaveRun(ctx, row); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func (a Archive) History(ctx context.Context, timer string) (History, error) {
	out := History{Items: []Run{}}
	if !Valid(timer, "") {
		return out, ErrTarget
	}
	e, readErr := a.Read(ctx, timer, "")
	if readErr == nil {
		if err := a.save(ctx, timer, e); err != nil {
			return out, err
		}
	}
	rows, err := schema.New(a.DB).TaskRuns(ctx, schema.TaskRunsParams{Timer: timer, Target: e.Service, Cutoff: a.Cutoff()})
	if err != nil {
		return out, err
	}
	if len(rows) == 0 && readErr != nil {
		return out, readErr
	}
	if len(rows) == 0 && e.Partial {
		return out, errors.New("task history incomplete")
	}
	out.Partial = e.Partial || readErr != nil || len(rows) > 500
	for _, row := range rows {
		if readErr == nil && row.Service != e.Service {
			continue
		}
		r := Run{ID: row.Invocation, Start: row.Started, End: row.Ended, Result: row.Result}
		if row.ExitCode.Valid {
			r.Exit = &row.ExitCode.Int64
		}
		out.Items = append(out.Items, r)
		if len(out.Items) == 500 {
			break
		}
	}
	return out, nil
}

func (a Archive) Logs(ctx context.Context, timer, id string) (Logs, error) {
	out := Logs{State: "missing", Lines: []Line{}}
	if id == "" || !Valid(timer, id) {
		return out, ErrTarget
	}
	q := schema.New(a.DB)
	r, err := q.RunForLogs(ctx, schema.RunForLogsParams{Timer: timer, Invocation: id, Cutoff: a.Cutoff()})
	if err == sql.ErrNoRows {
		return out, ErrTarget
	}
	if err != nil {
		return out, err
	}
	e, err := a.Read(ctx, timer, id)
	if err != nil {
		return out, err
	}
	if e.Service != r.Service || max(r.Started, r.Ended) < a.Cutoff() {
		return out, ErrTarget
	}
	if len(e.Lines) > 0 {
		if r.HasLogs == 0 {
			if err = q.MarkLogs(ctx, schema.MarkLogsParams{Timer: timer, Service: r.Service, Invocation: id}); err != nil {
				return out, err
			}
		}
		out.State = "available"
		out.Lines = e.Lines
	} else if r.HasLogs != 0 {
		out.State = "expired"
	}
	return out, nil
}

// 即使无人打开详情也保存可核实的摘要。逐项读取，不让慢单元阻塞其他 HTTP 请求的数据库连接。
func (a Archive) Collect(ctx context.Context, inventory Reader, reconcile func(context.Context)) {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for {
		if err := schema.New(a.DB).ExpireRuns(ctx, a.Cutoff()); err != nil && ctx.Err() == nil {
			slog.Error("task history cleanup failed")
		}
		if a.ReplicaFailures != nil {
			// 手动执行没有定时器。空 timer 不与现有计划混用，也不能用于查询任意日志。
			failures, err := a.ReplicaFailures(ctx)
			if (err != nil || a.saveBatch(ctx, "", failures) != nil) && ctx.Err() == nil {
				slog.Error("manual replication history unavailable")
			}
		}
		if inventory != nil && a.Read != nil {
			a.refresh(ctx, inventory)
		}
		reconcile(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (a Archive) refresh(ctx context.Context, inventory Reader) {
	list, err := inventory(ctx)
	if err != nil {
		return
	}
	for _, t := range list.Items {
		if ctx.Err() != nil {
			return
		}
		if !Valid(t.Name, "") {
			continue
		}
		e, err := a.Read(ctx, t.Name, "")
		if err != nil {
			continue
		}
		if err = a.save(ctx, t.Name, e); err != nil && ctx.Err() == nil {
			slog.Error("task history write failed")
		}
	}
}

type Failure struct {
	Timer string `json:"timer"`
	Ended int64  `json:"ended"`
}

// 首页只读取已归档的失败摘要，不逐项扫描定时器或日志。
func (a Archive) RecentFailures(ctx context.Context) ([]Failure, error) {
	rows, err := schema.New(a.DB).RecentFailures(ctx, schema.RecentFailuresParams{Cutoff: a.Cutoff(), NowMs: a.Now().UnixMilli()})
	if err != nil {
		return nil, err
	}
	out := make([]Failure, 0, len(rows))
	for _, r := range rows {
		out = append(out, Failure{r.Timer, r.Ended})
	}
	return out, nil
}
