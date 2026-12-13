package monitor

import (
	"context"
	"time"
)

type Policy struct {
	Days     int64 `json:"retentionDays"`
	Disabled bool  `json:"historyDisabled"`
	Active   int64 `json:"activeSeconds"`
	Idle     int64 `json:"idleSeconds"`
}

func (p Policy) Valid() bool {
	return p.Days >= 1 && p.Days <= 365 && p.Active >= 5 && p.Active <= 30 && p.Idle >= 60 && p.Idle <= 600
}

func (s *Sampler) Configure(p Policy) {
	s.flushMu.Lock()
	defer s.flushMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if p.Disabled {
		s.pending = nil
	}
	s.policy = p
	s.last.Policy = p
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

// 查看请求自行触发采样。空闲定时器只补足距上次样本已满空闲周期的缺口。
func (s *Sampler) Run(ctx context.Context) {
	for ctx.Err() == nil {
		s.mu.Lock()
		now := time.Now().UnixMilli()
		wait := s.policy.Idle * 1000
		if n := len(s.last.Points); n > 0 {
			elapsed := now - s.last.Points[n-1].At
			if elapsed >= 0 && elapsed < wait {
				wait -= elapsed
			} else {
				s.collect(now, s.policy.Idle)
			}
		} else {
			s.collect(now, s.policy.Idle)
		}
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-s.changed:
		case <-time.After(time.Duration(wait) * time.Millisecond):
		}
	}
}

func DefaultPolicy() Policy { return Policy{Days: 365, Active: 5, Idle: 60} }
