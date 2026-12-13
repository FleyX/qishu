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
	"time"
)

func Serve(ctx context.Context, c config.Config) error {
	var service *auth.Service
	if c.DataDir != "" {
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
	s := &http.Server{Addr: c.Listen, Handler: httpapi.Access(c, httpapi.New(web.Assets(), service, environment.New(c.Mode))), ReadTimeout: 10 * time.Second, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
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
