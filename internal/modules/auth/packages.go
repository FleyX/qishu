package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"strings"
	"sync"
	"time"

	"qishu/internal/database/schema"
	"qishu/internal/modules/environment"
	"qishu/internal/modules/packages"
)

type packageScanner interface {
	Missing(string) (bool, error)
	Invalidate()
	Read(context.Context, bool, *environment.Rescan) (environment.Snapshot, error)
}

type FeatureReview struct {
	Feature  string `json:"feature"`
	Software string `json:"software"`
	Resource string `json:"resource,omitempty"`
	Eligible bool   `json:"eligible"`
}

type PackageState struct {
	Reviews         []FeatureReview  `json:"reviews,omitempty"`
	InstallConflict []string         `json:"installConflict,omitempty"`
	InstallReason   string           `json:"installReason,omitempty"`
	Availability    string           `json:"availability,omitempty"`
	Target          string           `json:"target,omitempty"`
	Upgrade         *packages.Result `json:"upgrade,omitempty"`
	ID              string           `json:"id"`
	Status          string           `json:"status"`
	UpdatedAt       int64            `json:"updatedAt"`
	Request         packages.Request `json:"request"`
	Report          *packages.Report `json:"report,omitempty"`
}

func newPackageJob(mode string) packageJob {
	if mode == "native" {
		return packageJob{preview: packages.Preview}
	}
	return packageJob{}
}

type packageJob struct {
	scannedID string
	expiry    time.Time
	grant     packages.Frame
	mu        sync.Mutex
	state     PackageState
	cancel    context.CancelFunc
	done      chan struct{}
	closed    bool
	preview   func(context.Context, packages.Request) (packages.Report, error)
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
		state := j.state
		if state.ID == "" {
			state.Status = "unknown"
		}
		owner := packageOwner(token)
		if j.grant.Owner == owner && s.now().Before(j.expiry) && (j.grant.Query.Action != "install" || s.dependencyRefusal(j.grant.Query.Feature()) == "") {
			state.Target = j.grant.Target
		}
		if s.PackageOperation != nil {
			result := s.PackageOperation(ctx, packages.Frame{Action: "status", Owner: owner})
			if result.Code != "empty" {
				state.Upgrade = &result
				state.Reviews = s.packageReviews(ctx, result)
				if len(state.Reviews) == 1 {
					state.Availability = state.Reviews[0].Resource
				}
			}
			if _, err = s.Observe(ctx, token, true); err != nil {
				return PackageState{}, err
			}
		}
		return state, nil
	}
	if r.Action == "cancel" {
		if len(r.Names) != 1 || r.Names[0] != j.state.ID || j.grant.Owner != packageOwner(token) || j.grant.Query.Action != "install" {
			return PackageState{}, Confirmation
		}
		j.grant = packages.Frame{}
		j.state = PackageState{Status: "unknown"}
		return j.state, nil
	}
	if !r.Valid() {
		return PackageState{}, Invalid
	}
	if j.closed || j.cancel != nil {
		return PackageState{}, ScanBusy
	}
	if feature := r.Feature(); feature != "" {
		r = &packages.Request{Action: "install", Names: strings.Split(feature, ",")}
	}
	id := rand.Text()
	e := event{user.Username, "package_" + r.Action, id}
	if r.Feature() != "" {
		e.target += "-" + r.Feature()
	}
	if err = s.adminTx(ctx, token, event{"?", "packages", "-"}, true, func(q *schema.Queries) error {
		return s.record(ctx, q, e, "pending")
	}); err != nil {
		return PackageState{}, err
	}
	work, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	j.cancel = cancel
	j.done = make(chan struct{})
	j.grant = packages.Frame{}
	j.state = PackageState{ID: id, Status: "running", UpdatedAt: s.now().UnixMilli(), Request: *r}
	go func(req packages.Request) {
		defer cancel()
		var report packages.Report
		result := "failed"
		reason := ""
		if req.Feature() != "" {
			reason = s.dependencyRefusal(req.Feature())
		}
		if reason == "" && j.preview != nil {
			var previewErr error
			report, previewErr = j.preview(work, req)
			if previewErr == nil {
				result = "success"
			} else if req.Feature() != "" {
				reason = packages.InstallReason(previewErr)
			}
		}
		j.mu.Lock()
		defer j.mu.Unlock()
		defer close(j.done)
		j.cancel = nil
		if result == "success" {
			target := report.Target(req)
			if req.Action == "install" {
				reason = s.dependencyRefusal(req.Feature())
				if reason != "" {
					result = "failed"
				}
			}
			if target != "" && result == "success" {
				f := packages.Frame{Action: "prepare", Owner: packageOwner(token), Query: req, Digest: report.Digest, Target: target}
				var grant packages.Result
				if s.PackageOperation != nil {
					grant = s.PackageOperation(work, f)
				}
				if grant.Code == "ready" {
					f.Ticket = grant.Ticket
					f.Action = "upgrade"
					j.grant = f
					j.expiry = s.now().Add(2 * time.Minute)
				} else if req.Action == "install" {
					result, reason = "failed", "helper"
				}
			}
		}
		audit, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		if s.record(audit, schema.New(s.db), e, result) != nil {
			j.grant = packages.Frame{}
			result = "unknown"
		}
		if result == "failed" {
			j.state.InstallReason = reason
			j.state.InstallConflict = report.Conflicts
		} else if result == "success" {
			j.state.Report = &report
		}
		j.state.Status = result
		j.state.UpdatedAt = s.now().UnixMilli()
	}(*r)
	return j.state, nil
}

func packageOwner(token string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte("packages:"+token)))
}

type UpgradeInput struct {
	ID        string `json:"id"`
	Confirmed bool   `json:"confirmed"`
	Target    string `json:"target"`
	Password  string `json:"password"`
}

func (s *Service) Upgrade(ctx context.Context, token, source string, in UpgradeInput) (state PackageState, err error) {
	e := event{"?", "package_upgrade", "-"}
	defer s.failed(ctx, &e, &err)
	account, err := s.account(ctx, schema.New(s.db), token)
	if err != nil {
		return state, err
	}
	e.actor = account.Username
	if account.Role != "admin" {
		return state, Forbidden
	}
	j := &s.packages
	j.mu.Lock()
	defer j.mu.Unlock()
	f := j.grant
	if !s.now().Before(j.expiry) || !in.Confirmed || in.ID != j.state.ID || f.Owner != packageOwner(token) || in.Target != f.Target || in.Password == "" || j.closed || j.cancel != nil || s.PackageOperation == nil {
		return state, Confirmation
	}
	e.target = fmt.Sprintf("%s-%x", in.ID, sha256.Sum256([]byte(f.Target)))
	if f.Query.Feature() != "" {
		e.action = "package_install_confirm"
		e.target += "-" + f.Query.Feature()
		if s.dependencyRefusal(f.Query.Feature()) != "" {
			j.grant = packages.Frame{}
			return state, Confirmation
		}
	}
	checked, err := s.verify(ctx, account.Username, in.Password, source)
	if err != nil {
		return state, err
	}
	if checked != account {
		return state, Unauthorized
	}
	if err = s.adminTx(ctx, token, event{"?", "packages", "-"}, true, func(q *schema.Queries) error { return s.record(ctx, q, e, "pending") }); err != nil {
		return state, err
	}
	if _, err = s.Observe(ctx, token, true); err != nil {
		return state, err
	}
	j.grant = packages.Frame{}
	if !s.now().Before(j.expiry) || (f.Query.Action == "install" && s.dependencyRefusal(f.Query.Feature()) != "") {
		return state, Confirmation
	}
	j.state = PackageState{ID: in.ID, Status: "running", UpdatedAt: s.now().UnixMilli(), Request: packages.Request{Action: "upgrade"}}
	if f.Query.Action == "install" {
		j.state.Request.Names = f.Query.Names
	}
	work, cancel := context.WithTimeout(context.Background(), 125*time.Minute)
	j.cancel = cancel
	j.done = make(chan struct{})
	go func() {
		defer cancel()
		r := s.PackageOperation(work, f)
		for r.Code == "running" {
			select {
			case <-work.Done():
				r = packages.Result{Code: "unknown"}
			case <-time.After(2 * time.Second):
				next := s.PackageOperation(work, packages.Frame{Action: "status", Owner: f.Owner})
				if next.ID != r.ID {
					r = packages.Result{Code: "unknown"}
				} else {
					r = next
				}
			}
		}
		status := r.Code
		switch status {
		case "success", "partial", "failed":
		default:
			status = "unknown"
		}
		j.mu.Lock()
		defer j.mu.Unlock()
		defer close(j.done)
		j.cancel = nil
		scanCtx, stopScan := context.WithTimeout(context.Background(), 5*time.Second)
		s.packageReviews(scanCtx, r)
		stopScan()
		audit, stop := context.WithTimeout(context.Background(), 2*time.Second)
		defer stop()
		if s.record(audit, schema.New(s.db), e, status) != nil {
			status = "unknown"
		}
		j.state.Status = status
		j.state.UpdatedAt = s.now().UnixMilli()
	}()
	return j.state, nil
}

func (s *Service) dependencyRefusal(feature string) string {
	if s.PackageScanner == nil {
		return "check"
	}
	for _, name := range strings.Split(feature, ",") {
		missing, err := s.PackageScanner.Missing(name)
		if err != nil {
			return "check"
		}
		if !missing {
			return "present"
		}
	}
	return ""
}

// 持有 packages.mu。重启或查询中断后，首次看到 Helper 终态必须排除安装期间的缓存。
func (s *Service) packageReviews(ctx context.Context, r packages.Result) []FeatureReview {
	if r.Feature == "" || r.ID == "" || s.PackageScanner == nil {
		return nil
	}
	switch r.Code {
	case "success", "partial", "failed", "unknown":
	default:
		return nil
	}
	if s.packages.scannedID != r.ID {
		s.PackageScanner.Invalidate()
		defer s.scans.published.Add(1)
	}
	snapshot, err := s.PackageScanner.Read(ctx, true, nil)
	if err != nil || snapshot.Stale || snapshot.Failed || snapshot.Mode != "native" {
		return nil
	}

	s.packages.scannedID = r.ID
	states := map[string]string{}
	for _, row := range snapshot.Software {
		states[row.Name] = row.State
	}
	ready := snapshot.Helper != nil && *snapshot.Helper
	for _, tool := range []string{"apt", "python3", "python3-minimal", "python3-apt", "dpkg", "sqv", "debian-archive-keyring"} {
		ready = ready && states[tool] == "ok"
	}
	var reviews []FeatureReview
	for _, feature := range strings.Split(r.Feature, ",") {
		name := packages.DependencyPackage(feature)
		review := FeatureReview{Feature: feature, Software: states[name]}
		if review.Software == "" {
			review.Software = "unknown"
		}
		absent := feature == "smart"
		for _, row := range snapshot.Resources {
			if row.Name == feature && row.Installed != nil {
				review.Resource = row.State
				absent = !*row.Installed && row.State == "missing" && row.Reason == "absent"
			}
		}
		// 复扫和 Helper 的逐包证据必须一致，不能把未核实的目标直接带入新预览。
		if ready && absent && review.Software == "missing" {
			for _, actual := range r.Rows {
				pkg, _, _ := strings.Cut(actual.Name, ":")
				if pkg == name && actual.Status == "absent" && actual.Version == "" {
					review.Eligible = s.dependencyRefusal(feature) == ""
				}
			}
		}
		reviews = append(reviews, review)
	}
	return reviews
}
