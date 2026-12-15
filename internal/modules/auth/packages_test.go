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

func TestUpgradeConfirmation(t *testing.T) {
	s, _ := fixture(t)
	ctx := t.Context()
	token := signedIn(t, s, "test")
	defer s.StopScans()
	s.packages.preview = func(context.Context, packages.Request) (packages.Report, error) {
		return packages.Report{Changes: []packages.Row{{Name: "demo:amd64", Current: "1", Target: "2"}}}, nil
	}
	calls := 0
	s.PackageOperation = func(_ context.Context, f packages.Frame) packages.Result {
		switch f.Action {
		case "prepare":
			return packages.Result{Code: "ready", Ticket: "private"}
		case "upgrade":
			calls++
			return packages.Result{Code: "partial"}
		}
		return packages.Result{Code: "empty"}
	}
	job, err := s.Packages(ctx, token, &packages.Request{Action: "all"})
	if err != nil {
		t.Fatal(err)
	}
	<-s.packages.done
	in := UpgradeInput{ID: job.ID, Target: "wrong", Confirmed: true, Password: "synthetic"}
	if _, err = s.Upgrade(ctx, token, "test", in); err != Confirmation {
		t.Fatal(err)
	}
	in.Target = "demo:amd64=2"
	in.Password = "wrong"
	if _, err = s.Upgrade(ctx, token, "test", in); err == nil {
		t.Fatal("password")
	}
	in.Password = "synthetic"
	if calls != 0 {
		t.Fatal(calls)
	}
	request, cancel := context.WithCancel(ctx)
	_, err = s.Upgrade(request, token, "test", in)
	cancel()
	if err != nil {
		t.Fatal(err)
	}
	<-s.packages.done
	if _, err = s.Upgrade(ctx, token, "test", in); err != Confirmation || calls != 1 {
		t.Fatal(err, calls)
	}
	events, err := s.Audit(ctx, token, 0)
	if err != nil || len(events) < 3 || events[1].Result != "partial" || events[2].Result != "pending" {
		t.Fatal(err, events)
	}
}
