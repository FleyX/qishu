package auth

import (
	"context"
	"errors"
	"strings"
	"testing"

	"qishu/internal/modules/environment"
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

type dependencyScan struct {
	missing bool
	scans   int
}

func (s *dependencyScan) Missing(feature string) (bool, error) {
	return feature == "zfs" && s.missing, nil
}
func (s *dependencyScan) Invalidate() { s.scans++ }
func (s *dependencyScan) Read(context.Context, bool, *environment.Rescan) (environment.Snapshot, error) {
	return environment.Snapshot{Mode: "native", Resources: []environment.Resource{{Name: "zfs", State: "unavailable", Installed: new(true)}}}, nil
}
func TestDependencyConfirmation(t *testing.T) {
	s, _ := fixture(t)
	defer s.StopScans()
	ctx := t.Context()
	token := signedIn(t, s, "test")
	scan := &dependencyScan{}
	s.PackageScanner = scan
	s.packages.preview = func(context.Context, packages.Request) (packages.Report, error) {
		return packages.Report{Changes: []packages.Row{{Name: "zfsutils-linux:amd64", Kind: "regular", Target: "1"}}}, nil
	}
	calls := 0
	s.PackageOperation = func(_ context.Context, f packages.Frame) packages.Result {
		if f.Action == "prepare" {
			return packages.Result{Code: "ready", Ticket: "private"}
		}
		if f.Action == "upgrade" {
			calls++
		}
		return packages.Result{ID: "first", Code: "success", Feature: "zfs"}
	}
	preview := func() UpgradeInput {
		job, err := s.Packages(ctx, token, &packages.Request{Action: "install", Names: []string{"zfs"}})
		if err != nil {
			t.Fatal(err)
		}
		<-s.packages.done
		return UpgradeInput{ID: job.ID, Target: "zfsutils-linux:amd64=1", Confirmed: true, Password: "synthetic"}
	}
	preview()
	if s.packages.state.Status != "failed" || s.packages.state.InstallReason != "present" {
		t.Fatal("missing evidence")
	}
	scan.missing = true
	in := preview()
	scan.missing = false
	if _, err := s.Upgrade(ctx, token, "test", in); err != Confirmation || calls != 0 {
		t.Fatal(err, calls)
	}
	scan.missing = true
	in = preview()
	if _, err := s.Upgrade(ctx, token, "test", in); err != nil {
		t.Fatal(err)
	}
	<-s.packages.done
	state, err := s.Packages(ctx, token, nil)
	if err != nil || state.Availability != "unavailable" || state.Upgrade.Code != "success" || scan.scans != 1 || calls != 1 {
		t.Fatal(state, err)
	}
	events, err := s.Audit(ctx, token, 0)
	if err != nil || len(events) < 2 || events[0].Result != "success" || events[1].Result != "pending" || !strings.HasSuffix(events[0].Target, "-zfs") {
		t.Fatal(events, err)
	}
}

type recoveryScan struct {
	dependencyScan
	busy bool
}

func (s *recoveryScan) Read(ctx context.Context, admin bool, scan *environment.Rescan) (environment.Snapshot, error) {
	if s.busy {
		return environment.Snapshot{}, errors.New("busy")
	}
	if s.scans == 0 {
		return environment.Snapshot{Mode: "native", Resources: []environment.Resource{{Name: "zfs", State: "missing"}}}, nil
	}
	return s.dependencyScan.Read(ctx, admin, scan)
}

func TestRecoveredInstallationRescan(t *testing.T) {
	s, _ := fixture(t)
	defer s.StopScans()
	token := signedIn(t, s, "test")
	scan := &recoveryScan{}
	s.PackageScanner = scan
	result := packages.Result{ID: "first", Feature: "zfs"}
	s.PackageOperation = func(context.Context, packages.Frame) packages.Result { return result }
	check := func(code, want string, count int) {
		t.Helper()
		result.Code = code
		state, err := s.Packages(t.Context(), token, nil)
		if _, published := s.Revisions(); published != uint64(count) {
			t.Fatalf("environment revision %d, want %d", published, count)
		}
		if err != nil || state.Availability != want || scan.scans != count {
			t.Fatal(state, err, scan.scans)
		}
	}
	check("running", "", 0)
	check("unavailable", "", 0)
	check("success", "unavailable", 1)
	check("success", "unavailable", 1)
	result.ID = "second"
	scan.busy = true
	check("partial", "", 2)
	scan.busy = false
	check("partial", "unavailable", 3)
	check("partial", "unavailable", 3)
	result.ID = ""
	check("unknown", "", 3)
}

func TestInstallRefusal(t *testing.T) {
	s, _ := fixture(t)
	defer s.StopScans()
	token := signedIn(t, s, "test")
	s.packages.preview = func(context.Context, packages.Request) (packages.Report, error) {
		return packages.Report{}, errors.New("private source")
	}
	for _, want := range []string{"check", "apt"} {
		if want == "apt" {
			s.PackageScanner = &dependencyScan{missing: true}
		}
		if _, err := s.Packages(t.Context(), token, &packages.Request{Action: "install", Names: []string{"zfs"}}); err != nil {
			t.Fatal(err)
		}
		<-s.packages.done
		state, err := s.Packages(t.Context(), token, nil)
		if err != nil || state.InstallReason != want || state.Status != "failed" || state.Report != nil || state.Target != "" {
			t.Fatal(state, err)
		}
	}
}

type batchScan struct{ dependencyScan }

func (s *batchScan) Missing(feature string) (bool, error) {
	return feature == "smart" || s.missing, nil
}

func TestBatchAuthorization(t *testing.T) {
	s, _ := fixture(t)
	defer s.StopScans()
	ctx := t.Context()
	token := signedIn(t, s, "test")
	scan := &batchScan{dependencyScan{missing: true}}
	s.PackageScanner = scan
	s.packages.preview = func(_ context.Context, r packages.Request) (packages.Report, error) {
		if strings.Join(r.Names, ",") != "rclone,smart" {
			t.Error(r)
		}
		return packages.Report{Changes: []packages.Row{{Name: "rclone:amd64", Kind: "regular", Target: "1"}, {Name: "smartmontools:amd64", Kind: "regular", Target: "2"}}}, nil
	}
	calls := 0
	s.PackageOperation = func(_ context.Context, f packages.Frame) packages.Result {
		switch f.Action {
		case "prepare":
			return packages.Result{Code: "ready", Ticket: "private"}
		case "upgrade":
			calls++
			return packages.Result{Code: "success", Feature: f.Query.Feature(), ID: "operation"}
		}
		return packages.Result{Code: "empty"}
	}
	preview := func() UpgradeInput {
		job, err := s.Packages(ctx, token, &packages.Request{Action: "install", Names: []string{"smart", "rclone", "smart"}})
		if err != nil {
			t.Fatal(err)
		}
		<-s.packages.done
		return UpgradeInput{ID: job.ID, Confirmed: true, Target: "rclone:amd64=1,smartmontools:amd64=2", Password: "synthetic"}
	}
	deny := func(in UpgradeInput) {
		t.Helper()
		if _, err := s.Upgrade(ctx, token, "test", in); err != Confirmation {
			t.Fatal(err)
		}
	}
	in := preview()
	if _, err := s.Packages(ctx, token, &packages.Request{Action: "cancel", Names: []string{in.ID}}); err != nil {
		t.Fatal(err)
	}
	deny(in)
	in = preview()
	scan.missing = false
	deny(in)
	scan.missing = true
	deny(in)
	in = preview()
	s.packages.expiry = s.now()
	deny(in)
	in = preview()
	changed := in
	changed.Target = "smartmontools:amd64=2"
	deny(changed)
	if calls != 0 {
		t.Fatal(calls)
	}
	if _, err := s.Upgrade(ctx, token, "test", in); err != nil {
		t.Fatal(err)
	}
	<-s.packages.done
	deny(in)
	if calls != 1 || scan.scans != 1 {
		t.Fatal(calls, scan.scans)
	}
}

type reviewScan struct {
	batchScan
	snapshot environment.Snapshot
}

func (s *reviewScan) Read(context.Context, bool, *environment.Rescan) (environment.Snapshot, error) {
	return s.snapshot, nil
}

func TestRecoveredBatchReview(t *testing.T) {
	s, _ := fixture(t)
	defer s.StopScans()
	token := signedIn(t, s, "test")
	scan := &reviewScan{snapshot: environment.Snapshot{Mode: "native", Helper: new(true), Software: []environment.Software{
		{Name: "smartmontools", State: "missing"}, {Name: "zfsutils-linux", State: "broken"},
	}, Resources: []environment.Resource{{Name: "zfs", State: "unavailable", Installed: new(true)}}}}
	for _, tool := range []string{"apt", "python3", "python3-minimal", "python3-apt", "dpkg", "sqv", "debian-archive-keyring"} {
		scan.snapshot.Software = append(scan.snapshot.Software, environment.Software{Name: tool, State: "ok"})
	}
	s.PackageScanner = scan
	result := packages.Result{ID: "recovered", Feature: "smart,zfs", Code: "partial", Rows: []packages.Actual{
		{Name: "smartmontools:amd64", Target: "1", Status: "absent"},
		{Name: "zfsutils-linux:amd64", Target: "1", Version: "1", Status: "install ok installed"},
	}}
	s.PackageOperation = func(_ context.Context, f packages.Frame) packages.Result {
		if f.Action != "status" {
			t.Fatal(f.Action)
		}
		return result
	}
	read := func() []FeatureReview {
		state, err := s.Packages(t.Context(), token, nil)
		if err != nil || state.Availability != "" || state.Upgrade.ID != "recovered" {
			t.Fatal(state, err)
		}
		return state.Reviews
	}
	scan.snapshot.Failed = true
	if len(read()) != 0 {
		t.Fatal("failed scan")
	}
	scan.snapshot.Failed = false
	rows := read()
	if len(rows) != 2 || !rows[0].Eligible || rows[1].Eligible || rows[1].Resource != "unavailable" || rows[1].Software != "broken" {
		t.Fatal(rows)
	}
	result.Rows[0].Status = ""
	if read()[0].Eligible {
		t.Fatal("unknown package")
	}
	result.Rows[0].Status = "absent"
	scan.snapshot.Software[2].State = "broken"
	if read()[0].Eligible {
		t.Fatal("broken apt")
	}
	scan.snapshot.Stale = true
	if len(read()) != 0 || scan.scans != 2 {
		t.Fatal(scan.scans)
	}
}
