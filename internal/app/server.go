package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"qishu/internal/config"
	"qishu/internal/httpapi"
	"qishu/web"
	"time"
)

func Serve(ctx context.Context, c config.Config) error {
	s := &http.Server{Addr: c.Listen, Handler: httpapi.New(web.Assets()), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	result := make(chan error, 1)
	go func() { result <- s.ListenAndServe() }()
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
