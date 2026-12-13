package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"qishu/internal/app"
	"qishu/internal/config"
	"qishu/internal/helper"
	"syscall"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		slog.Error("qishu", "error", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 1 {
		switch args[0] {
		case "version":
			fmt.Println("qishu dev")
			return nil
		case "helper":
			return helper.Run()
		case "serve":
			c, err := config.Load()
			if err != nil {
				return err
			}
			ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer cancel()
			return app.Serve(ctx, c)
		}
	}
	return fmt.Errorf("usage: qishu serve|helper|version")
}
