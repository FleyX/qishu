package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"qishu/internal/app"
	"qishu/internal/config"
	"qishu/internal/database"
	"qishu/internal/helper"
	"qishu/internal/modules/environment"
	"qishu/internal/modules/power"
	"syscall"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		slog.Error("qishu", "error", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 2 && args[0] == "power-due" {
		return power.RunDue(args[1])
	}
	if len(args) == 2 && args[0] == "access-repair" {
		c, err := config.Load()
		if err != nil {
			return err
		}
		return app.RepairAccess(context.Background(), c, args[1])
	}
	if len(args) == 2 && (args[0] == "admin-init" || args[0] == "admin-reset") {
		return admin(args[1], args[0] == "admin-reset")
	}
	if len(args) == 1 {
		switch args[0] {
		case "version":
			fmt.Println("qishu dev")
			return nil
		case "doctor":
			c, err := config.Load()
			if err != nil {
				return err
			}
			return environment.Doctor(context.Background(), c.Mode, os.Stdout)
		case "db-check":
			c, err := config.Load()
			if err != nil {
				return err
			}
			version, err := database.Check(context.Background(), c.DataDir)
			if err != nil {
				return fmt.Errorf("%w。请保留原件并参见 docs/database.md", err)
			}
			fmt.Printf("schema_version=%d integrity=ok\n", version)
			return nil
		case "helper", "serve":
			ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer cancel()
			if args[0] == "helper" {
				return helper.Run(ctx)
			}
			c, err := config.Load()
			if err != nil {
				return err
			}
			if c.Mode == "native" {
				go helper.Monitor(ctx)
			}
			return app.Serve(ctx, c)
		}
	}
	return fmt.Errorf("usage: qishu access-repair PORT|serve|helper|doctor|db-check|version|admin-init USER|admin-reset USER")
}
