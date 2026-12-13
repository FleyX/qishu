package helper

import "errors"

// Run 在特权协议和调用方校验落地前拒绝启动。
func Run() error { return errors.New("helper is unavailable in Phase 0") }
