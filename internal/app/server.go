package app

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"qishu/internal/config"
	"qishu/internal/database"
	"qishu/internal/helper"
	"qishu/internal/httpapi"
	"qishu/internal/modules/auth"
	"qishu/internal/modules/disks"
	"qishu/internal/modules/environment"
	"qishu/internal/modules/monitor"
	"qishu/internal/modules/network"
	"qishu/internal/modules/tasks"
	"qishu/internal/modules/zfs"
	"qishu/web"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

func Serve(ctx context.Context, c config.Config) error {
	var service *auth.Service
	if c.DataDir != "" {
		lock, err := lockState(c.DataDir, "web.lock", syscall.LOCK_SH)
		if err != nil {
			return err
		}
		defer lock.Close()
		instance, err := lockState(c.DataDir, "web-instance.lock", syscall.LOCK_EX)
		if err != nil {
			return err
		}
		defer instance.Close()
		// 初次加载与取得服务锁之间可能已经完成一次恢复。
		if !currentConfig(c) {
			return config.Conflict
		}
		// 未决备份可能对应尚未核验的配置，不能据此收紧会话。
		if _, err := os.Lstat(filepath.Join(c.DataDir, "settings.pending")); !os.IsNotExist(err) {
			return config.Recovery
		}
		db, err := database.Open(ctx, c.DataDir)
		if err != nil {
			return err
		}
		defer db.Close()
		service = auth.New(db, c)
		service.ObservationOnly = c.Mode == "native" && config.ObservationOnly()
		if c.Mode == "native" {
			service.TaskArchive.Read = helper.Evidence
			service.Protection = helper.Protection
			service.Journal = helper.Journal
			service.ProcessOperation = helper.Processes
			service.ServiceOperation = helper.Services
			service.PowerOperation = helper.Power
			service.PackageOperation = helper.Packages
			service.IdentityOperation = helper.Identities
			service.DirectoryOperation = helper.Directories
			service.FileTransfer = helper.Transfer
			service.TaskArchive.ReplicaFailures = helper.ReplicaFailures
		} else {
			service.TaskArchive.Read = func(context.Context, string, string) (tasks.Evidence, error) { return tasks.Evidence{}, nil }
		}
		if err = service.ApplyPolicy(ctx); err != nil {
			return err
		}
	}

	l, err := listen(ctx, c.Listen, (&net.ListenConfig{}).Listen, 250*time.Millisecond)
	if err != nil {
		return err
	}
	return serve(ctx, c, l, service, monitor.New(c.Mode))
}

type endpoint struct {
	server      *http.Server
	listener    net.Listener
	retired     atomic.Bool
	stopStreams context.CancelFunc
	draining    *sync.WaitGroup
	exiting     context.Context
}

// 切换时先关闭监听，允许正在提交配置的请求送回响应。旧连接不再受理新请求。
func (e *endpoint) retire() {
	if e == nil || e.retired.Swap(true) {
		return
	}
	e.stopStreams()
	e.listener.Close()
	e.draining.Add(1)
	go func() {
		defer e.draining.Done()
		// 候选和回退可能各等待 7.75 秒重试和 2 秒探测，不能提前截断提交响应。
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer context.AfterFunc(e.exiting, func() { time.AfterFunc(5*time.Second, cancel) })()
		defer cancel()
		if e.server.Shutdown(ctx) != nil {
			e.server.Close()
		}
	}()
}

func serve(ctx context.Context, c config.Config, l net.Listener, service *auth.Service, live *monitor.Sampler) error {
	defer l.Close()
	pools := zfs.New(c.Mode)
	if service != nil {
		if err := service.LoadSampling(ctx, live); err != nil {
			return err
		}
		if c.DataDir != "" {
			defer live.StartHistory(c.DataDir)()
			service.BackupMetrics = live.Snapshot
		}
		workerCtx, stop := context.WithCancel(ctx)
		var workers sync.WaitGroup
		defer func() { stop(); workers.Wait() }()
		if !service.ObservationOnly {
			samples := live.AlertSamples()
			workers.Go(func() { service.RunDeliveries(workerCtx) })
			workers.Go(func() { service.RunSmartAlerts(workerCtx) })
			workers.Go(func() { service.RunAlerts(workerCtx, samples) })
		}

		if c.Mode == "native" && !service.ObservationOnly {
			workers.Go(func() { service.RunServiceAlerts(workerCtx) })
		}
		workers.Go(func() { live.Run(workerCtx) })
		workers.Go(func() { service.RunNotificationCleanup(workerCtx) })
		if !service.ObservationOnly && c.Mode == "native" && service.PowerOperation != nil {
			workers.Go(func() { service.RunPowerNotifications(workerCtx) })
		}
		if !service.ObservationOnly {
			workers.Go(func() {
				var inventory tasks.Reader
				if c.Mode == "native" {
					inventory = tasks.New(c.Mode)
				}
				service.TaskArchive.Collect(workerCtx, inventory, func(ctx context.Context) {
					service.ReconcileFailures(ctx)
					if c.Mode == "native" {
						service.ReconcileGoals(ctx, pools)
					}
				})
			})
		}
		if err := service.RecoverScans(ctx); err != nil {
			return err
		}
		defer service.StopScans()
	}
	scanner := environment.New(c.Mode)
	if service != nil {
		service.PackageScanner = scanner
		if _, err := scanner.Read(ctx, true, nil); err != nil {
			slog.Warn("initial environment scan failed")
		}
	}
	handler := httpapi.New(web.Assets(), service, scanner, live, tasks.New(c.Mode), disks.New(c.Mode), pools, zfs.NewDatasets(c.Mode, pools), zfs.NewMonitor(c.Mode, pools, helper.PoolEvents), network.New(c.Mode, helper.Listeners))
	failed := make(chan error, 1)
	var active *endpoint
	var draining sync.WaitGroup
	defer draining.Wait()
	exiting, exit := context.WithCancel(context.Background())
	defer exit()
	start := func(c config.Config, l net.Listener, id string) error {
		streams, stop := context.WithCancel(ctx)
		e := &endpoint{listener: l, stopStreams: stop, draining: &draining, exiting: exiting}
		next := httpapi.Access(c, handler)
		proof := rand.Text()
		ready := make(chan struct{})
		defer close(ready)
		s := &http.Server{ReadTimeout: 10 * time.Second, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second,
			BaseContext: func(net.Listener) context.Context { return auth.Listener(ctx, id) },
			Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/health" {
					<-ready
				}
				if e.retired.Load() {
					w.Header().Set("Connection", "close")
					w.WriteHeader(503)
					return
				}
				if r.URL.Path == "/api/health" {
					w.Header().Set("X-Qishu-Instance", proof)
				}
				// 旧订阅立即结束，提交请求仍可返回待确认信息。
				if r.URL.Path == "/api/events" || r.URL.Path == "/api/transfer" {
					stream, cancel := context.WithCancel(r.Context())
					defer cancel()
					defer context.AfterFunc(streams, cancel)()
					r = r.WithContext(stream)
				}
				next.ServeHTTP(w, r)
			})}
		e.server = s
		if c.Mode == "native" && len(c.TrustedProxies) == 0 {
			cert, err := certificate(c.DataDir, l.Addr().(*net.TCPAddr).IP)
			if err != nil {
				stop()
				l.Close()
				return err
			}
			s.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
		}
		switching := active != nil
		active = e
		go func() {
			var err error
			if s.TLSConfig != nil {
				err = s.ServeTLS(l, "", "")
			} else {
				err = s.Serve(l)
			}
			if !e.retired.Load() {
				select {
				case failed <- err:
				default:
				}
			}
		}()
		if switching {
			if err := e.probe(c, proof); err != nil {
				e.retire()
				return err
			}
		}
		return nil
	}
	if service != nil {
		service.SwitchAccess = func(next config.Config, id string) error {
			active.retire()
			l, err := listen(ctx, next.Listen, (&net.ListenConfig{}).Listen, 250*time.Millisecond)
			if err == nil {
				err = start(next, l, id)
			}
			if err != nil && id == "" {
				select {
				case failed <- config.Recovery:
				default:
				}
			}
			return err
		}
	}
	if err := start(c, l, ""); err != nil {
		return err
	}
	slog.Info("starting web", "listen", c.Listen, "mode", c.Mode)
	var err error
	select {
	case err = <-failed:
	case <-ctx.Done():
	}
	if service != nil {
		service.StopSettings()
	}
	active.retire()
	return err
}

// 复核本实例的真实 TCP、TLS 和 HTTP 响应。代理后端或排除本机的策略必须仍拒绝本机直连。
func (e *endpoint) probe(c config.Config, proof string) error {
	addr := *e.listener.Addr().(*net.TCPAddr)
	if addr.IP.IsUnspecified() {
		addr.IP = net.IPv6loopback
		if e.listener.Addr().(*net.TCPAddr).IP.To4() != nil {
			addr.IP = net.IPv4(127, 0, 0, 1)
		}
	}
	scheme := "http"
	tr := &http.Transport{DisableKeepAlives: true}
	if tc := e.server.TLSConfig; tc != nil {
		scheme = "https"
		pool := x509.NewCertPool()
		pool.AddCert(tc.Certificates[0].Leaf)
		tr.TLSClientConfig = &tls.Config{RootCAs: pool, ServerName: "localhost", MinVersion: tls.VersionTLS12}
	}
	client := http.Client{Transport: tr, Timeout: 2 * time.Second}
	resp, err := client.Get(scheme + "://" + addr.String() + "/api/health")
	if err != nil {
		return config.Recovery
	}
	defer resp.Body.Close()
	want := 200
	if !httpapi.DirectAllowed(c, addr.AddrPort().Addr().Unmap()) {
		want = 403
	}
	if resp.Header.Get("X-Qishu-Instance") != proof || resp.StatusCode != want {
		return config.Recovery
	}
	return nil
}

// 数据库仅在打开时锁目录。Web 另锁固定文件，退出只关闭，避免重建文件绕过仍在持有的锁。
var errWebLock = errors.New("无法取得 web.lock，请检查文件权限及其他 Web 实例")

func lockWeb(dir string) (*os.File, error) {
	return lockState(dir, "web.lock", syscall.LOCK_EX)
}

func lockState(dir, name string, mode int) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, errWebLock
	}
	info, err := f.Stat()
	if err != nil || info.Mode() != 0600 || info.Size() != 0 {
		f.Close()
		return nil, errWebLock
	}
	stat := info.Sys().(*syscall.Stat_t)
	if stat.Uid != uint32(os.Geteuid()) || stat.Nlink != 1 ||
		syscall.Flock(int(f.Fd()), mode|syscall.LOCK_NB) != nil {
		f.Close()
		return nil, errWebLock
	}
	if _, err := os.Lstat(filepath.Join(dir, "restore.pending")); !os.IsNotExist(err) {
		f.Close()
		return nil, errRestorePending
	}
	if _, err := os.Lstat(filepath.Join(dir, "reset.pending")); !os.IsNotExist(err) {
		f.Close()
		return nil, errResetPending
	}
	return f, nil
}
