package helper

import (
	"context"
	"encoding/json"
	"io"
	"qishu/internal/modules/network"
	"time"
)

const listenersFrame = "network listeners\n"

func Listeners(ctx context.Context) ([]network.Listener, error) {
	var out []network.Listener
	err := readEvidence(ctx, listenersFrame, &out)
	if err == nil && out == nil {
		err = io.ErrUnexpectedEOF
	}
	return out, err
}
func serveListeners(w io.Writer) {
	ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer cancel()
	if rows, err := network.ReadListeners(ctx); err == nil {
		if b, e := json.Marshal(rows); e == nil && len(b) <= evidenceLimit {
			w.Write(b)
		}
	}
}
