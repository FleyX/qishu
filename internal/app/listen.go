package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"syscall"
	"time"
)

func listen(ctx context.Context, address string, bind func(context.Context, string, string) (net.Listener, error), delay time.Duration) (net.Listener, error) {
	for attempt := 1; ; attempt++ {
		l, err := bind(ctx, "tcp", address)
		if err == nil {
			return l, nil
		}
		if attempt == 6 || !errors.Is(err, syscall.EADDRNOTAVAIL) {
			return nil, fmt.Errorf("监听失败，请核对地址和端口（尝试 %d 次）: %w", attempt, err)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
			delay *= 2
		}
	}
}
