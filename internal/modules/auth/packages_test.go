package auth

import (
	"context"
	"errors"
	"testing"

	"qishu/internal/modules/packages"
)

func TestPackageRefreshLifecycle(t *testing.T) {
	s, _ := fixture(t)
	token := signedIn(t, s, "test")
	ctx := t.Context()
	request, cancel := context.WithCancel(ctx)
	defer cancel()
	defer s.StopScans()
	release := make(chan struct{})
	s.packages.preview = func(work context.Context, r packages.Request) (packages.Report, error) {
		select {
		case <-work.Done():
			return packages.Report{}, work.Err()
		case <-release:
		}
		if r.Action == "all" {
			return packages.Report{}, errors.New("private source")
		}
		return packages.Report{Updates: []packages.Row{{Name: "demo:amd64"}}}, nil
	}
	job, err := s.Packages(request, token, &packages.Request{Action: "refresh"})
	if err != nil || job.Status != "running" {
		t.Fatal(job, err)
	}
	cancel()
	if _, err = s.Packages(ctx, token, &packages.Request{Action: "all"}); err != ScanBusy {
		t.Fatal(err)
	}
	close(release)
	<-s.packages.done
	state, err := s.Packages(ctx, token, nil)
	if err != nil || state.ID != job.ID || state.Status != "success" || state.Report.Updates[0].Name != "demo:amd64" {
		t.Fatal(state, err)
	}
	job, err = s.Packages(ctx, token, &packages.Request{Action: "all"})
	if err != nil || job.Report != nil {
		t.Fatal(job, err)
	}
	<-s.packages.done
	state, err = s.Packages(ctx, token, nil)
	if err != nil || state.Status != "failed" || state.Report != nil {
		t.Fatal(state, err)
	}
	events, err := s.Audit(ctx, token, 0)
	if err != nil || len(events) < 4 || events[0].Target != job.ID || events[0].Result != "failed" || events[1].Result != "pending" {
		t.Fatal(events, err)
	}
}
