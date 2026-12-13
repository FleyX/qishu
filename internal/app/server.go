package app

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"qishu/internal/config"
	"qishu/internal/database"
	"qishu/internal/httpapi"
	"qishu/internal/modules/auth"
	"qishu/internal/modules/environment"
	"qishu/web"
	"syscall"
	"time"
)

func Serve(ctx context.Context, c config.Config) error {
	var service *auth.Service
	if c.DataDir != "" {
		lock, err := lockWeb(c.DataDir)
		if err != nil {
			return err
		}
		defer lock.Close()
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
		if err = service.ApplyPolicy(ctx); err != nil {
			return err
		}
	}

	l, err := listen(ctx, c.Listen, (&net.ListenConfig{}).Listen, 250*time.Millisecond)
	if err != nil {
		return err
	}
	return serve(ctx, c, l, service)
}

func serve(ctx context.Context, c config.Config, l net.Listener, service *auth.Service) error {
	defer l.Close()
	if service != nil {
		if err := service.RecoverScans(ctx); err != nil {
			return err
		}
		defer service.StopScans()
	}
	s := &http.Server{BaseContext: func(net.Listener) context.Context { return ctx }, Addr: c.Listen, Handler: httpapi.Access(c, httpapi.New(web.Assets(), service, environment.New(c.Mode))), ReadTimeout: 10 * time.Second, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	if c.Mode == "native" && len(c.TrustedProxies) == 0 {
		cert, err := certificate(c.DataDir, l.Addr().(*net.TCPAddr).IP)
		if err != nil {
			return err
		}
		s.TLSConfig = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}
	}
	result := make(chan error, 1)
	go func() {
		if s.TLSConfig != nil {
			result <- s.ServeTLS(l, "", "")
			return
		}
		result <- s.Serve(l)
	}()
	slog.Info("starting web", "listen", c.Listen, "mode", c.Mode)
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.Shutdown(shutdown); err != nil {
			return err
		}
		if err := <-result; !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}

// 数据库仅在打开时锁目录。Web 另锁固定文件，退出只关闭，避免重建文件绕过仍在持有的锁。
var errWebLock = errors.New("无法取得 web.lock，请检查文件权限及其他 Web 实例")

func lockWeb(dir string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(dir, "web.lock"), os.O_CREATE|os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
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
		syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		f.Close()
		return nil, errWebLock
	}
	return f, nil
}
