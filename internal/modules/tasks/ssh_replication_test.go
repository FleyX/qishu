package tasks

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// 只在回环地址提供固定探测响应，永不执行客户端发来的命令。
func serveProbe(listener net.Listener, config *ssh.ServerConfig) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		go func() {
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
			server, channels, requests, err := ssh.NewServerConn(conn, config)
			if err != nil {
				return
			}
			defer server.Close()
			go ssh.DiscardRequests(requests)
			for ch := range channels {
				if ch.ChannelType() != "session" {
					return
				}
				session, commands, err := ch.Accept()
				if err != nil {
					return
				}
				defer session.Close()
				for request := range commands {
					var payload struct{ Command string }
					if request.Type != "exec" || ssh.Unmarshal(request.Payload, &payload) != nil || payload.Command != "qishu-v1 WyJwcm9iZSJd" {
						_ = request.Reply(false, nil)
						continue
					}
					_ = request.Reply(true, nil)
					_, _ = session.Write([]byte("qishu-v1\n"))
					_, _ = session.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
					_ = session.Close()
					break
				}
			}
		}()
	}
}

func TestSSHCredentials(t *testing.T) {
	for _, bin := range []string{"/usr/bin/ssh", "/usr/bin/ssh-keygen"} {
		if _, err := os.Stat(bin); err != nil {
			t.Skip(bin)
		}
	}
	dir := t.TempDir()
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	authorized := filepath.Join(dir, "authorized")
	config := &ssh.ServerConfig{PublicKeyCallback: func(meta ssh.ConnMetadata, pub ssh.PublicKey) (*ssh.Permissions, error) {
		data, _ := os.ReadFile(authorized)
		expected, _, _, _, err := ssh.ParseAuthorizedKey(data)
		if err == nil && meta.User() == "replica" && bytes.Equal(expected.Marshal(), pub.Marshal()) {
			return nil, nil
		}
		return nil, fmt.Errorf("denied")
	}}
	config.AddHostKey(signer)
	go serveProbe(listener, config)
	root := filepath.Join(dir, "credentials")
	code := strings.NewReplacer("/etc/qishu-replication", root, "os.geteuid() == 0", "True", "info.st_uid == 0", "info.st_uid == os.geteuid()").Replace(credentialBody)
	call := func(want string, action string, params ...string) []byte {
		t.Helper()
		c := &Credential{Name: "vault", Operation: action}
		if action == "create" {
			c.Address = "127.0.0.1"
			c.Port = listener.Addr().(*net.TCPAddr).Port
			c.User = "replica"
			c.HostKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
			c.Fingerprint = params[0]
			c.Direction = "push"
			c.Dataset = "b/copy"
		}
		q := Request{Action: "previewCredential", Owner: hash(dir), Credential: c}
		out := credential(t.Context(), q, code)
		if out.Code == "ok" {
			q.Action = "applyCredential"
			q.Confirmed = true
			q.Draft = out.Draft
			out = credential(t.Context(), q, code)
			if credential(t.Context(), q, code).Code != "conflict" {
				t.Fatal("replayed")
			}
		}
		if out.Code != want || strings.Contains(out.Authorization, "PRIVATE KEY") {
			t.Fatalf("%s unexpected status %v", action, out.Code)
		}
		return []byte(out.Authorization)
	}
	create := func(want string, fp string) []byte {
		return call(want, "create", fp)
	}
	create("invalid", "SHA256:wrong")
	first := create("ok", ssh.FingerprintSHA256(signer.PublicKey()))
	authorize := func(data []byte) {
		if !bytes.HasPrefix(data, []byte("restrict,command=")) {
			t.Fatal("missing restrictions")
		}
		if err := os.WriteFile(authorized, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(first, call("ok", "public")) {
		t.Fatal("wrong candidate")
	}
	call("peer_denied", "activate")
	authorize(first)
	call("ok", "activate")
	call("ok", "test")
	runner := strings.NewReplacer("/etc/qishu-replication", root, "info.st_uid == 0", "info.st_uid == os.geteuid()").Replace(replicationBody)
	checkPeer := func(ok bool) {
		t.Helper()
		err := exec.Command("python3", "-I", "-c", "__name__='test'\n"+runner+"\nconfig=dict(direction='push',peer='vault',target='b/copy',window='')\nconnect()").Run()
		if (err == nil) != ok {
			t.Fatalf("runner probe: %v", err)
		}
	}
	checkPeer(true)
	next := call("ok", "rotate")
	call("peer_denied", "activate")
	call("ok", "test")
	authorize(next)
	call("peer_denied", "test")
	call("ok", "activate")
	call("ok", "test")
	if err := os.WriteFile(filepath.Join(root, "vault", "hosts"), []byte("invalid\n"), 0600); err != nil {
		t.Fatal(err)
	}
	call("peer_identity", "test")
	checkPeer(false)
	call("ok", "unlink")
	// 在隔离目录中分别中断创建和第二次改名，不能将部分发布当作普通冲突。
	checkIncomplete := func() {
		t.Helper()
		r := credential(t.Context(), Request{Owner: hash(dir), Action: "previewCredential", Credential: &Credential{Operation: "test", Name: "vault"}}, code)
		if r.Code != "ok" || r.CredentialState != "incomplete" || r.Draft.Revision != "" {
			t.Fatal("partial publication must be read-only")
		}
	}
	native := code
	code = strings.Replace(native, "with open(name + '/hosts', 'x') as f:", "raise OSError()\n        with open(name + '/hosts', 'x') as f:", 1)
	create("unknown", ssh.FingerprintSHA256(signer.PublicKey()))
	checkIncomplete()
	if _, err := os.Stat(filepath.Join(root, "vault")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "vault"), filepath.Join(root, "partial")); err != nil {
		t.Fatal(err)
	}
	code = native
	authorize(create("ok", ssh.FingerprintSHA256(signer.PublicKey())))
	code = strings.Replace(native, "os.replace('next.pub', 'key.pub')", "raise OSError()", 1)
	call("unknown", "activate")
	checkIncomplete()
	checkPeer(false)
	if _, err := os.Stat(filepath.Join(root, "vault", "key")); err != nil {
		t.Fatal(err)
	}
	code = native
	if err := os.Rename(filepath.Join(root, "vault"), filepath.Join(root, "partial_activation")); err != nil {
		t.Fatal(err)
	}
	authorize(create("ok", ssh.FingerprintSHA256(signer.PublicKey())))
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	call("peer_unavailable", "activate")
	call("ok", "unlink")
	call("conflict", "test")
}

func TestSSHReplication(t *testing.T) {
	for _, direction := range []string{"push", "pull"} {
		p := Replication{Source: "a/data", Target: "b/copy", Peer: "vault", Direction: direction}
		if !p.Valid() {
			t.Fatal(direction)
		}
		for _, peer := range []string{"", "../vault", "-oProxyCommand", "vault\n"} {
			p.Peer = peer
			if p.Valid() {
				t.Fatal(peer)
			}
		}
	}
	code, err := os.ReadFile("ssh_replication_test.py")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("python3", "-IB", "-c", "__name__='test'\n"+strings.ReplaceAll(replicationBody, "info.st_uid == 0", "info.st_uid == os.geteuid()")+string(code))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
}
