package main

import (
	"bufio"
	"context"
	"fmt"
	"golang.org/x/term"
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
	if len(args) == 2 && args[0] == "restore" {
		c, err := config.Load()
		if err != nil {
			return err
		}
		if term.IsTerminal(int(os.Stdin.Fd())) {
			return fmt.Errorf("请从离线介质重定向恢复私钥至标准输入")
		}
		old, err := app.Restore(context.Background(), c, args[1], os.Stdin)
		if err != nil {
			return err
		}
		fmt.Printf("原状态保存在 %s。启动前核对账户、访问范围和证书，重扫系统资源并复核原生身份。请重新授权目录，核对目标并轮换凭据后逐个启用通知。\n", old)
		return nil
	}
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
		case "reset":
			if !term.IsTerminal(int(os.Stdin.Fd())) {
				return fmt.Errorf("清除须从本机交互终端确认")
			}
			c, err := config.Load()
			if err != nil {
				return err
			}
			err = app.Reset(context.Background(), c, func(path string, count int) bool {
				phrase := "RESET " + c.DataDir
				fmt.Fprintf(os.Stderr, "将永久清除 %q 中 %d 个面板文件（含迁移副本、账户、会话、审计、渠道秘密、任务摘要、监控历史、HTTPS 私钥和备份公钥绑定），重置配置 %q。保留独立密文和主机业务。无法撤销。请核对已停服并输入 %q（不含引号）确认：", c.DataDir, count, path, phrase)
				line, e := bufio.NewReader(os.Stdin).ReadString('\n')
				return e == nil && line == phrase+"\n"
			})
			if err == nil {
				fmt.Println("面板已清除。请隔离网络，重新初始化管理员并核对监听、新证书及备份密钥。")
			}
			return err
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
		case "backup-run":
			c, err := config.Load()
			if err != nil {
				return err
			}
			ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
			defer cancel()
			return app.ScheduledBackup(ctx, c)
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
	return fmt.Errorf("usage: qishu reset|restore FILE|access-repair PORT|backup-run|serve|helper|doctor|db-check|version|admin-init USER|admin-reset USER")
}
