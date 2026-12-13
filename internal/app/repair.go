package app

import (
	"context"
	"net"
	"os"
	"strconv"

	"qishu/internal/config"
	"qishu/internal/database"
	"qishu/internal/modules/auth"
)

func RepairAccess(ctx context.Context, c config.Config, port string) error {
	p, err := strconv.ParseUint(port, 10, 16)
	if c.DataDir == "" || err != nil || p == 0 || os.Getenv("QISHU_LISTEN") != "" {
		return config.InvalidPolicy
	}
	lock, err := lockWeb(c.DataDir)
	if err != nil {
		return err
	}
	defer lock.Close()
	l, err := net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(int(p)))
	if err != nil {
		return err
	}
	defer l.Close()
	if c.Mode == "native" {
		if _, err = certificate(c.DataDir, net.IPv4(127, 0, 0, 1)); err != nil {
			return err
		}
	}
	if _, err = database.Check(ctx, c.DataDir); err != nil {
		return err
	}
	db, err := database.Open(ctx, c.DataDir)
	if err != nil {
		return err
	}
	defer db.Close()
	return auth.New(db, c).RepairAccess(ctx, l.Addr().String())
}
