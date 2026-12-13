package helper

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func temporary(t *testing.T) endpoint {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0710); err != nil {
		t.Fatal(err)
	}
	uid := uint32(os.Geteuid())
	return endpoint{filepath.Join(dir, "helper.sock"), uid, uint32(os.Getegid()), uid}
}

func start(t *testing.T, e endpoint) func() {
	t.Helper()
	l, err := e.listen()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := e.serve(ctx, l); err != nil {
			t.Error(err)
		}
	}()
	stop := func() { cancel(); <-done }
	t.Cleanup(stop)
	return stop
}

func TestRecovery(t *testing.T) {
	e := temporary(t)
	available := func() bool { return probe(t.Context(), e.path, e.owner) }
	if available() {
		t.Fatal("offline")
	}
	stop := start(t, e)
	if !available() || probe(t.Context(), e.path, e.owner+1) {
		t.Fatal("server identity")
	}
	if err := os.Chmod(e.path, 0600); err != nil {
		t.Fatal(err)
	}
	if available() {
		t.Fatal("unsafe mode")
	}
	stop()
	if available() {
		t.Fatal("stale capability")
	}
	stop = start(t, e)
	if !available() {
		t.Fatal("restart")
	}
	stop()
	e.caller++
	start(t, e)
	if available() {
		t.Fatal("caller identity")
	}
}

func TestRejectFrames(t *testing.T) {
	e := temporary(t)
	start(t, e)
	for _, frame := range []string{"task a.service \n", "task a.timer --all\n", "task ../a.timer \n", "task a.timer \ntask b.timer \n", "exec id\n", "diagnose ../x\n", "diagnose /x\n", request + "x", request + request, strings.Repeat("a", 4096), ""} {
		c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: e.path, Net: "unix"})
		if err != nil {
			t.Fatal(err)
		}
		c.SetDeadline(time.Now().Add(2 * timeout))
		if frame != "" {
			if _, err := io.WriteString(c, frame); err != nil {
				t.Fatal(err)
			}
			c.CloseWrite()
		}
		b, err := io.ReadAll(c)
		c.Close()
		if len(b) != 0 || os.IsTimeout(err) {
			t.Fatalf("unexpected response %q, %v", b, err)
		}
	}
	if !probe(t.Context(), e.path, e.owner) {
		t.Fatal("blocked")
	}
}

func TestUnsafePaths(t *testing.T) {
	e := temporary(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Dir(e.path), link); err != nil {
		t.Fatal(err)
	}
	linked := e
	linked.path = filepath.Join(link, "helper.sock")
	if l, err := linked.listen(); err == nil {
		l.Close()
		t.Fatal("directory link")
	}
	target := filepath.Join(t.TempDir(), "target")
	if err := os.WriteFile(target, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, e.path); err != nil {
		t.Fatal(err)
	}
	if l, err := e.listen(); err == nil {
		l.Close()
		t.Fatal("socket link")
	}
	if !e.matches(target, 0600) {
		t.Fatal("target changed")
	}
}

func TestHelperIdentity(t *testing.T) {
	if os.Getuid() != 0 && Run(t.Context()) == nil {
		t.Fatal("non-root")
	}
}
