package httpapi

import (
	"bufio"
	"qishu/internal/modules/network"

	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"qishu/internal/config"
	"qishu/internal/database"
	"qishu/internal/modules/auth"
	"qishu/internal/modules/environment"
)

type slowStream struct {
	*httptest.ResponseRecorder
	blocked, release chan struct{}
}

func (w *slowStream) FlushError() error {
	close(w.blocked)
	<-w.release
	return io.ErrClosedPipe
}

func TestStreamReauth(t *testing.T) {
	ctx := t.Context()
	db, err := database.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := config.Config{Mode: "mock", IdleSeconds: 7200, LifetimeSeconds: 604800, FailureLimit: 5}
	s := auth.New(db, c)
	if err = s.Admin(ctx, "owner", "synthetic", false); err != nil {
		t.Fatal(err)
	}
	token, err := s.Login(ctx, "owner", "synthetic", "loopback")
	if err != nil {
		t.Fatal(err)
	}
	scanner := environment.New("mock")
	server := httptest.NewServer(Access(c, New(nil, s, scanner, nil, nil, nil, nil, nil, nil, network.Reader{})))
	defer server.Close()
	client := server.Client()
	client.Timeout = 4 * time.Second
	open := func(status int) *http.Response {
		t.Helper()
		r, _ := http.NewRequestWithContext(ctx, "GET", server.URL+"/api/events?topic=operations&topic=environment", nil)
		r.AddCookie(&http.Cookie{Name: "qishu", Value: token})
		res, err := client.Do(r)
		if err != nil || res.StatusCode != status {
			t.Fatal(res, err)
		}
		return res
	}
	read := func() (*http.Response, *bufio.Reader) {
		res := open(200)
		b := bufio.NewReader(res.Body)
		for _, want := range []string{"data: operations\n", "\n", "data: environment\n", "\n"} {
			if got, err := b.ReadString('\n'); err != nil || got != want {
				t.Fatal(got, err)
			}
		}
		return res, b
	}
	// 让一个客户端始终阻塞在网络写入，另一个客户端仍应能订阅、提交与补取。
	slow := &slowStream{httptest.NewRecorder(), make(chan struct{}), make(chan struct{})}
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		events(slow, httptest.NewRequestWithContext(ctx, "GET", "/api/events?topic=environment", nil), s, token)
	}()
	defer func() { close(slow.release); <-finished }()
	select {
	case <-slow.blocked:
	case <-time.After(time.Second):
		t.Fatal("missing initial notification")
	}
	first, _ := read()
	first.Body.Close()
	id, err := s.Submit(ctx, token, scanner.Read)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; ; i++ {
		rows, err := s.Operations(ctx, token, "")
		if err != nil || len(rows) != 1 || rows[0].ID != id || i > 100 {
			t.Fatal(rows, err)
		}
		if rows[0].Status == "done" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	res, b := read()
	defer res.Body.Close()
	if err = s.Logout(ctx, token); err != nil {
		t.Fatal(err)
	}
	other, err := s.Login(ctx, "owner", "synthetic", "loopback")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Submit(ctx, other, scanner.Read); err != nil {
		t.Fatal(err)
	}
	if data, err := io.ReadAll(b); err != nil || len(data) != 0 {
		t.Fatal(string(data), err)
	}
	open(401).Body.Close()

	// 降权后原连接不能再收到管理员事件，重新登录只允许只读主题。
	create := auth.Mutation{Action: "create", Username: "second", Role: "admin", NewPassword: "synthetic", Confirmed: true, Password: "synthetic", ConfirmUsername: "second"}
	if err := s.Manage(ctx, other, "loopback", create); err != nil {
		t.Fatal(err)
	}
	token, err = s.Login(ctx, "second", "synthetic", "loopback")
	if err != nil {
		t.Fatal(err)
	}
	res, b = read()
	defer res.Body.Close()
	accounts, err := s.Accounts(ctx, other)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range accounts {
		if a.Username == "second" {
			if err := s.Manage(ctx, other, "loopback", auth.Mutation{Action: "switch", ID: a.ID, Role: a.Role, Username: a.Username, Confirmed: true}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if data, err := io.ReadAll(b); err != nil || len(data) != 0 {
		t.Fatal(string(data), err)
	}
	open(401).Body.Close()
	token, err = s.Login(ctx, "second", "synthetic", "loopback")
	if err != nil {
		t.Fatal(err)
	}
	open(403).Body.Close()
}
