package auth

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"qishu/internal/database/schema"
)

type DashboardItem struct {
	ID         string `json:"id"`
	Width      string `json:"width"`
	Visibility string `json:"visibility"`
}

type DashboardLayout struct {
	Username string          `json:"username"`
	Items    []DashboardItem `json:"items"`
}

func (d DashboardLayout) valid() bool {
	remaining := map[string]bool{"monitor": true, "tasks": true, "favorites": true}
	// 旧版只保存三个组件，仍须完整校验，不能接受任意残缺布局。
	if len(d.Items) != 3 {
		for _, id := range []string{"network", "disks", "pools", "arc", "protection", "failures", "operations", "services", "inbox", "pages"} {
			remaining[id] = true
		}
	}
	for _, item := range d.Items {
		if !remaining[item.ID] || (item.Width != "full" && item.Width != "half") || (item.Visibility != "shown" && item.Visibility != "hidden") {
			return false
		}
		delete(remaining, item.ID)
	}
	return d.Items != nil && (len(d.Items) == 0 || len(remaining) == 0)
}

func (s *Service) Dashboard(ctx context.Context, token string) (DashboardLayout, error) {
	var out DashboardLayout
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	q := schema.New(tx)
	a, err := s.account(ctx, q, token)
	if err != nil {
		return out, err
	}
	out.Username = a.Username
	raw, err := q.Dashboard(ctx, a.ID)
	switch err {
	case sql.ErrNoRows:
		out.Items = []DashboardItem{}
	case nil:
		if err = json.Unmarshal([]byte(raw), &out.Items, json.RejectUnknownMembers(true)); err != nil {
			return out, err
		}
		if !out.valid() || len(out.Items) == 0 {
			return out, Invalid
		}
	default:
		return out, err
	}
	return out, tx.Commit()
}

func (s *Service) ChangeDashboard(ctx context.Context, token string, d DashboardLayout) (err error) {
	e := event{"?", "dashboard_change", "-"}
	defer s.failed(ctx, &e, &err)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := schema.New(tx)
	a, err := s.account(ctx, q, token)
	if err != nil {
		return err
	}
	e.actor, e.target = a.Username, a.Username
	// 其他标签页可能已切换账户，旧草稿不能写入新会话。
	if d.Username != a.Username {
		return Forbidden
	}
	if !d.valid() {
		return Invalid
	}
	if len(d.Items) == 0 {
		err = q.ResetDashboard(ctx, a.ID)
	} else {
		raw, marshalErr := json.Marshal(d.Items)
		if marshalErr != nil {
			return marshalErr
		}
		err = q.SetDashboard(ctx, schema.SetDashboardParams{AccountID: a.ID, Layout: string(raw)})
	}
	if err != nil {
		return err
	}
	if err = s.record(ctx, q, e, "success"); err != nil {
		return err
	}
	if err = q.Touch(ctx, schema.TouchParams{Digest: digest(token), LastSeen: s.now().UnixNano()}); err != nil {
		return err
	}
	return tx.Commit()
}
