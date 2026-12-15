package processes

import (
	"context"
	"crypto/rand"
	"fmt"
	"regexp"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

type Request struct {
	Action    string `json:"action"`
	PID       int    `json:"pid,omitempty"`
	Start     int64  `json:"start,omitempty"`
	Identity  string `json:"identity,omitempty"`
	Confirmed bool   `json:"confirmed,omitempty"`
	Ticket    string `json:"ticket,omitempty"`
}
type Frame struct {
	Owner  string  `json:"owner"`
	Admin  bool    `json:"admin"`
	Target string  `json:"target,omitempty"`
	Query  Request `json:"query"`
}
type Result struct {
	Code   string `json:"code"`
	Rows   []Row  `json:"rows,omitempty"`
	Ticket string `json:"ticket,omitempty"`
}

var digest = regexp.MustCompile("^[0-9a-f]{64}$")
var ticket = regexp.MustCompile("^[A-Z2-7]{26}$")

func (q Request) Label() string { return fmt.Sprintf("%d@%d", q.PID, q.Start) }
func (q Request) Valid() bool {
	if q.Action == "summary" || q.Action == "list" {
		return q == Request{Action: q.Action}
	}
	if q.PID <= 1 || q.PID > 4194304 || q.Start <= 0 || !digest.MatchString(q.Identity) {
		return false
	}
	if !q.Confirmed {
		return q.Action == "terminate" && q.Ticket == ""
	}
	return (q.Action == "terminate" || q.Action == "force") && ticket.MatchString(q.Ticket)
}
func (f Frame) Valid() bool {
	if !digest.MatchString(f.Owner) || !f.Query.Valid() || (!f.Admin && f.Query.Action != "summary") {
		return false
	}
	if f.Query.Action == "force" {
		return f.Target == f.Query.Label()
	}
	return f.Target == ""
}

type handle interface {
	close()
	send(unix.Signal) error
	exited(int) (bool, error)
}
type pidfd int

func (p pidfd) close()                   { unix.Close(int(p)) }
func (p pidfd) send(s unix.Signal) error { return unix.PidfdSendSignal(int(p), s, nil, 0) }
func (p pidfd) exited(ms int) (bool, error) {
	f := []unix.PollFd{{Fd: int32(p), Events: unix.POLLIN}}
	_, err := unix.Poll(f, ms)
	if f[0].Revents&(unix.POLLERR|unix.POLLNVAL) != 0 {
		return false, unix.EBADF
	}
	return f[0].Revents&(unix.POLLIN|unix.POLLHUP) != 0, err
}

type grant struct {
	frame Frame
	until time.Time
	h     handle
}
type Manager struct {
	mu     sync.Mutex
	grants map[string]grant
	open   func(int) (handle, error)
	read   func(int) Row
}

func Native() *Manager {
	return &Manager{
		grants: map[string]grant{},
		open: func(pid int) (handle, error) {
			fd, err := unix.PidfdOpen(pid, 0)
			return pidfd(fd), err
		},
		read: func(pid int) Row { return sample("/proc", pid, users(), 0, true) },
	}
}

func (m *Manager) issue(f Frame, h handle, code string) Result {
	key := rand.Text()
	f.Query.Confirmed = true
	f.Query.Ticket = key
	if code == "running" {
		f.Query.Action = "force"
		f.Target = f.Query.Label()
	}
	m.grants[key] = grant{f, time.Now().Add(2 * time.Minute), h}
	time.AfterFunc(2*time.Minute, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if g, ok := m.grants[key]; ok {
			delete(m.grants, key)
			g.h.close()
		}
	})
	return Result{Code: code, Ticket: key}
}

func (m *Manager) Apply(ctx context.Context, f Frame) Result {
	if !f.Valid() {
		return Result{Code: "unsafe"}
	}
	q := f.Query
	if q.PID == 0 {
		var names map[int]string
		if q.Action == "list" {
			names = users()
		}
		return list(ctx, "/proc", names)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	changed := Result{Code: "changed"}
	var h handle
	g, ok := m.grants[q.Ticket]
	if q.Confirmed {
		if !ok {
			return changed
		}
		delete(m.grants, q.Ticket)
		if g.frame != f {
			g.h.close()
			return changed
		}
		h = g.h
	} else {
		if len(m.grants) >= 64 {
			return Result{Code: "unavailable"}
		}
		var err error
		h, err = m.open(q.PID)
		if err != nil {
			return changed
		}
	}
	// 从预览一直固定到最后一次发送，数字 PID 后续复用也不会指向新进程。
	keep := false
	defer func() {
		if !keep {
			h.close()
		}
	}()
	r := m.read(q.PID)
	dead, err := h.exited(0)
	if dead || err != nil || r.Detail == nil || r.PID != q.PID || !r.Allowed || r.Identity != q.Identity || r.Start != q.Start || ctx.Err() != nil {
		return changed
	}
	if !q.Confirmed {
		keep = true
		return m.issue(f, h, "ok")
	}
	if !time.Now().Before(g.until) {
		return changed
	}
	sig := unix.SIGTERM
	if q.Action == "force" {
		sig = unix.SIGKILL
	}
	if err = h.send(sig); err != nil {
		if err == unix.ESRCH {
			return changed
		}
		return Result{Code: "failed"}
	}
	dead, err = h.exited(1000)
	if err != nil {
		return Result{Code: "unknown"}
	}
	if dead {
		return Result{Code: "ok"}
	}
	if sig == unix.SIGTERM {
		keep = true
		return m.issue(f, h, "running")
	}
	return Result{Code: "unknown"}
}
