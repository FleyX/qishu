package main

import (
	"context"
	"errors"
	"fmt"
	"golang.org/x/term"
	"io"
	"os"
	"qishu/internal/app"
	"qishu/internal/config"
	"qishu/internal/database"
	"qishu/internal/modules/auth"
	"strings"
	"time"
)

func admin(name string, reset bool) error {
	c, err := config.Load()
	if err != nil {
		return err
	}
	if c.DataDir == "" {
		return errors.New("请指定 QISHU_DATA_DIR")
	}
	var data []byte
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprint(os.Stderr, "新密码（8 至 72 字节）：")
		data, err = term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
	} else {
		data, err = io.ReadAll(io.LimitReader(os.Stdin, 75))
	}
	password := strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
	if err != nil || strings.ContainsAny(password, "\r\n") || len(data) >= 75 {
		return errors.New("请从标准输入提供一行密码")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	lock, err := app.LockAdmin(c.DataDir)
	if err != nil {
		return err
	}
	defer lock.Close()
	if reset {
		if _, err = database.Check(ctx, c.DataDir); err != nil {
			return err
		}
	}
	db, err := database.Open(ctx, c.DataDir)
	if err != nil {
		return err
	}
	defer db.Close()
	return auth.New(db, c).Admin(ctx, name, password, reset)
}
