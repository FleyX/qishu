package config

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func fixture(t *testing.T, data string) (string, string) {
	t.Helper()
	if os.Getuid() == 0 {
		t.Skip("Web 只支持普通账户")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	state := filepath.Join(dir, "state")
	must(t, os.WriteFile(path, []byte(data), 0600))
	must(t, os.Mkdir(state, 0700))
	t.Setenv("QISHU_MODE", "")
	t.Setenv("QISHU_LISTEN", "")
	t.Setenv("QISHU_CONFIG", path)
	t.Setenv("QISHU_DATA_DIR", state)
	return path, state
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestIdentity(t *testing.T) {
	for _, ids := range [][2]int{{0, 0}, {0, 1000}, {1000, 0}, {1000, 1001}} {
		if _, err := load(ids[0], ids[1]); err == nil {
			t.Fatalf("accepted %v", ids)
		}
	}
}

func TestLoad(t *testing.T) {
	_, state := fixture(t, `{"mode":"native","listen":"[::1]:8080"}`)
	c, err := Load()
	must(t, err)
	if !reflect.DeepEqual(c, Config{IdleSeconds: 7200, LifetimeSeconds: 604800, FailureLimit: 5, HistoryLimit: 20, Mode: "native", Listen: "[::1]:8080", DataDir: state}) {
		t.Fatal(c)
	}
	t.Setenv("QISHU_LISTEN", "127.0.0.1:9090")
	t.Setenv("QISHU_MODE", "mock")
	c, err = Load()
	must(t, err)
	if c.Mode != "mock" || c.Listen != "127.0.0.1:9090" {
		t.Fatal(c)
	}
	for _, key := range []string{"QISHU_CONFIG", "QISHU_MODE", "QISHU_LISTEN", "QISHU_DATA_DIR"} {
		t.Setenv(key, "")
	}
	c, err = Load()
	must(t, err)
	if !reflect.DeepEqual(c, Config{IdleSeconds: 7200, LifetimeSeconds: 604800, FailureLimit: 5, HistoryLimit: 20, Mode: "mock", Listen: "127.0.0.1:7380"}) {
		t.Fatal(c)
	}
	for key, value := range map[string]string{"QISHU_MODE": "secret", "QISHU_LISTEN": "[::1%secret]:80", "QISHU_CONFIG": state + "/secret", "QISHU_DATA_DIR": state + "/secret"} {
		t.Setenv(key, value)
		rejected(t)
		t.Setenv(key, "")
	}
}

func rejected(t *testing.T) {
	t.Helper()
	if _, err := Load(); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestInvalidConfigPreserved(t *testing.T) {
	for _, data := range []string{"", "null", `{"listen":null}`, `{"mode":"secret"}`, `{"secret":"extra"}`, `{"mode":"mock","mode":"native"}`, `{"listen":"0.0.0.0:8080"}`, `{"listen":"127.0.0.1:0"}`, `{} {}`, "{}" + strings.Repeat(" ", 65536)} {
		path, _ := fixture(t, data)
		rejected(t)
		got, err := os.ReadFile(path)
		must(t, err)
		if string(got) != data {
			t.Fatal("config changed")
		}
	}
}

func TestUnsafePaths(t *testing.T) {
	path, state := fixture(t, "{}")
	if err := checkDataDir(filepath.Dir(path), os.Getuid()+1); err == nil {
		t.Fatal("foreign owner")
	}
	for _, tc := range []struct {
		path string
		mode os.FileMode
	}{
		{path, 0644}, {path, 0620}, {path, 0200}, {state, 0750}, {state, 0500}, {filepath.Dir(path), 0777},
	} {
		before, err := os.Stat(tc.path)
		must(t, err)
		must(t, os.Chmod(tc.path, tc.mode))
		rejected(t)
		after, err := os.Stat(tc.path)
		must(t, err)
		if after.Mode().Perm() != tc.mode {
			t.Fatal("mode changed")
		}
		must(t, os.Chmod(tc.path, before.Mode().Perm()))
	}
	must(t, os.Symlink(path, path+".link"))
	must(t, os.Symlink(state, state+".link"))
	t.Setenv("QISHU_DATA_DIR", state+".link")
	rejected(t)
	t.Setenv("QISHU_DATA_DIR", state)
	t.Setenv("QISHU_CONFIG", path+".link")
	rejected(t)
	t.Setenv("QISHU_CONFIG", path)
	must(t, os.Link(path, path+".hard"))
	rejected(t)
}

func TestACLPreserved(t *testing.T) {
	if _, err := exec.LookPath("setfacl"); err != nil {
		t.Skip("缺少 setfacl")
	}
	path, state := fixture(t, "{}")
	must(t, exec.Command("setfacl", "-m", "u:0:r--", path).Run())
	read := func() string {
		out, err := exec.Command("getfacl", "-cp", path, state).Output()
		must(t, err)
		return string(out)
	}
	before := read()
	rejected(t)
	if read() != before {
		t.Fatal("ACL changed")
	}
	t.Setenv("QISHU_CONFIG", "")
	must(t, exec.Command("setfacl", "-m", "d:o::r-x", state).Run())
	before = read()
	rejected(t)
	if read() != before {
		t.Fatal("default ACL changed")
	}
}

func TestNativeAccess(t *testing.T) {
	fixture(t, `{"trustedNetworks":["192.0.2.0/24"],"trustedProxies":["::1/128"]}`)
	t.Setenv("QISHU_MODE", "native")
	c, err := Load()
	must(t, err)
	if c.Listen != "[::]:7380" || len(c.TrustedNetworks) != 1 || len(c.TrustedProxies) != 1 {
		t.Fatal(c)
	}
	t.Setenv("QISHU_LISTEN", "192.0.2.1:9443")
	c, err = Load()
	must(t, err)
	if c.Listen != "192.0.2.1:9443" {
		t.Fatal(c)
	}
	for _, data := range []string{`{"mode":"native","trustedNetworks":[]}`, `{"mode":"native","trustedNetworks":["192.0.2.1/24"]}`, `{"mode":"native","trustedProxies":null}`, `{"mode":"native","trustedProxies":["secret"]}`, `{"trustedProxies":["127.0.0.1/32"]}`, `{"listen":""}`} {
		fixture(t, data)
		rejected(t)
	}
}

func TestAuthPolicy(t *testing.T) {
	fixture(t, `{"idleSeconds":3,"lifetimeSeconds":60,"failureLimit":2}`)
	c, err := Load()
	must(t, err)
	if c.IdleSeconds != 3 || c.LifetimeSeconds != 60 || c.FailureLimit != 2 {
		t.Fatal(c)
	}
	for _, bad := range []string{`{"idleSeconds":0}`, `{"lifetimeSeconds":-1}`, `{"failureLimit":101}`} {
		fixture(t, bad)
		if _, err = Load(); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestNotificationDays(t *testing.T) {
	fixture(t, "{}")
	for _, raw := range []string{"0", "3651", "one"} {
		t.Setenv("QISHU_NOTIFICATION_DAYS", raw)
		if _, err := Load(); err == nil {
			t.Fatal(raw)
		}
	}
	t.Setenv("QISHU_NOTIFICATION_DAYS", "14")
	c, err := Load()
	if err != nil || c.NotificationDays != 14 {
		t.Fatal(c.NotificationDays, err)
	}
}

func TestTaskDays(t *testing.T) {
	fixture(t, "{}")
	for _, raw := range []string{"0", "3651", "one"} {
		t.Setenv("QISHU_TASK_DAYS", raw)
		if _, err := Load(); err == nil {
			t.Fatal(raw)
		}
	}
	t.Setenv("QISHU_TASK_DAYS", "14")
	c, err := Load()
	if err != nil || c.TaskDays != 14 {
		t.Fatal(c.TaskDays, err)
	}
}

func TestNotificationTargets(t *testing.T) {
	fixture(t, "{}")
	const key = "QISHU_NOTIFICATION_TARGETS"
	for _, raw := range []string{"localhost:443", "127.0.0.1:443", "[::1]:465", "169.254.169.254:443", "8.8.8.8:465", "10.0.0.1:0", "10.0.0.1:65536", "10.0.0.0/8:443", "[fd00::1%eth0]:465", "[::ffff:10.0.0.1]:443", "10.0.0.1:443,", "10.0.0.1:443,secret"} {
		t.Setenv(key, raw)
		if _, err := Load(); err == nil || strings.Contains(err.Error(), raw) {
			t.Fatal(raw, err)
		}
	}
	t.Setenv(key, "10.0.0.1:8443,[fd00::1]:2465")
	c, err := Load()
	if err != nil || len(c.NotificationTargets) != 2 || c.NotificationTargets[0].String() != "10.0.0.1:8443" || c.NotificationTargets[1].String() != "[fd00::1]:2465" {
		t.Fatal(err)
	}
	fixture(t, `{"notificationTargets":["10.0.0.1:8443"]}`)
	if _, err := Load(); err == nil {
		t.Fatal("accepted deployment policy in settings")
	}
}
