package auth

import (
	"context"
	"crypto/rand"
	"sync"
	"time"

	"qishu/internal/database/schema"
	"qishu/internal/modules/packages"
)

type PackageState struct {
	ID        string           `json:"id"`
	Status    string           `json:"status"`
	UpdatedAt int64            `json:"updatedAt"`
	Request   packages.Request `json:"request"`
	Report    *packages.Report `json:"report,omitempty"`
}

func newPackageJob(mode string) packageJob {
	if mode == "native" {
		return packageJob{preview: packages.Preview}
	}
	return packageJob{}
}

type packageJob struct {
	mu      sync.Mutex
	state   PackageState
	cancel  context.CancelFunc
	done    chan struct{}
	closed  bool
	preview func(context.Context, packages.Request) (packages.Report, error)
}

func (j *packageJob) close() {
	j.mu.Lock()
	j.closed = true
	done := j.done
	if j.cancel != nil {
		j.cancel()
	}
	j.mu.Unlock()
	if done != nil {
		<-done
	}
}

func (s *Service) Packages(ctx context.Context, token string, r *packages.Request) (PackageState, error) {
	j := &s.packages
	j.mu.Lock()
	defer j.mu.Unlock()
	user, err := s.Observe(ctx, token, true)
	if err != nil {
		return PackageState{}, err
	}
	if r == nil {
		if j.state.ID == "" {
			return PackageState{Status: "unknown"}, nil
		}
		return j.state, nil
	}
	if !r.Valid() {
		return PackageState{}, Invalid
	}
	if j.closed || j.cancel != nil {
		return PackageState{}, ScanBusy
	}
	id := rand.Text()
	e := event{user.Username, "package_" + r.Action, id}
	if err = s.adminTx(ctx, token, event{"?", "packages", "-"}, true, func(q *schema.Queries) error {
		return s.record(ctx, q, e, "pending")
	}); err != nil {
		return PackageState{}, err
	}
	work, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	j.cancel = cancel
	j.done = make(chan struct{})
	j.state = PackageState{ID: id, Status: "running", UpdatedAt: s.now().UnixMilli(), Request: *r}
	go func(req packages.Request) {
		defer cancel()
		var report packages.Report
		result := "failed"
		if j.preview != nil {
			var previewErr error
			if report, previewErr = j.preview(work, req); previewErr == nil {
				result = "success"
			}
		}
		j.mu.Lock()
		defer j.mu.Unlock()
		defer close(j.done)
		j.cancel = nil
		audit, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		if s.record(audit, schema.New(s.db), e, result) != nil {
			result = "unknown"
		}
		j.state.Status = result
		j.state.UpdatedAt = s.now().UnixMilli()
		if result == "success" {
			j.state.Report = &report
		}
	}(*r)
	return j.state, nil
}
