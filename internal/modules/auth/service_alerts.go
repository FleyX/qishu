package auth

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"qishu/internal/database/schema"
	"qishu/internal/modules/services"
)

type serviceIncident struct {
	Cause    services.State
	Repeated bool
}

type serviceStops struct {
	mu         sync.Mutex
	generation uint64
	stamps     map[string]string
}

// 只返回尚未解除的停止告警，避免将关注策略或历史通知当作实时状态。
func (s *Service) StoppedAlerts(ctx context.Context) ([]string, error) {
	a, err := readAlerts(ctx, schema.New(s.db))
	if err != nil || !a.Policy.Rules["service"].Enabled {
		return nil, err
	}
	names := []string{}
	for name, incident := range a.ServiceIncidents {
		if incident.Cause == services.Stopped && a.Policy.Services[name] == "watch" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names, nil
}

func (s *Service) RunServiceAlerts(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		if err := s.sampleServices(ctx, services.Observe); err != nil && ctx.Err() == nil {
			slog.Error("service alert evaluation failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) sampleServices(ctx context.Context, observe func(context.Context, []string) (map[string]services.Observation, error)) error {
	a, err := readAlerts(ctx, schema.New(s.db))
	if err != nil || !a.Policy.Rules["service"].Enabled {
		return err
	}
	targets := slices.Collect(maps.Keys(a.ServiceIncidents))
	for name, mode := range a.Policy.Services {
		if _, ok := a.ServiceIncidents[name]; !ok && mode == "watch" {
			targets = append(targets, name)
		}
	}
	stops := &s.serviceStops
	stops.mu.Lock()
	generation := stops.generation
	stops.mu.Unlock()
	states, readErr := observe(ctx, targets)
	stops.mu.Lock()
	defer stops.mu.Unlock()
	if generation != stops.generation {
		return readErr
	}
	for name, stamp := range stops.stamps {
		state, ok := states[name]
		if ok && state.State == services.Stopped && state.StopStamp == stamp {
			delete(states, name)
		} else if ok || a.Policy.Services[name] != "watch" {
			delete(stops.stamps, name)
		}
	}
	if err = s.serviceAlerts(ctx, a.Policy.Revision, states); err != nil {
		return err
	}
	return readErr
}

func (s *Service) serviceAlerts(ctx context.Context, revision int64, states map[string]services.Observation) error {
	if len(states) == 0 {
		return nil
	}
	native := s.nativeDelivery()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	q := schema.New(tx)
	a, err := readAlerts(ctx, q)
	if err != nil {
		return err
	}
	p := a.Policy
	rule := p.Rules["service"]
	if !rule.Enabled || revision != p.Revision {
		return nil
	}
	if a.ServiceIncidents == nil {
		a.ServiceIncidents = map[string]serviceIncident{}
	}
	now := s.now()
	changed := false
	for name, observation := range states {
		state := observation.State
		if p.Services[name] == "ignore" {
			continue
		}
		incident, active := a.ServiceIncidents[name]
		v := alert{level: rule.Level, text: name}
		switch {
		case state == services.Failed || state == services.Stopped && p.Services[name] == "watch":
			same := active && incident.Cause == state
			if same && incident.Repeated {
				continue
			}
			if same {
				v.reason = "repeat"
			}
			a.ServiceIncidents[name] = serviceIncident{Cause: state, Repeated: same}
			if state == services.Failed {
				v.text += " 服务失败 / failed"
			} else {
				v.text += " 关注服务停止 / stopped"
			}
		case state == services.Healthy && active:
			delete(a.ServiceIncidents, name)
			changed = true
			if !p.Recovery {
				continue
			}
			v.text += " 服务恢复 / recovered"
		default:
			continue
		}
		changed = true
		if err = s.enqueue(ctx, q, p, v, now, native); err != nil {
			return err
		}
	}
	if !changed {
		return nil
	}
	if err = a.save(ctx, q); err != nil {
		return err
	}
	return tx.Commit()
}
