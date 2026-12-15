package database

import (
	"bytes"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func oldDatabase(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	db, err := open(t.Context(), dir, migrations[:1])
	must(t, err)
	defer db.Close()
	_, err = db.Exec(`
 INSERT INTO accounts VALUES(7,'tester','synthetic','admin',0);
 INSERT INTO audit_events VALUES(2,'tester','scan','host','ok',100);
 INSERT INTO operations VALUES('a','scan','done',100,'ok',100);`)
	must(t, err)
	return dir
}

func records(t *testing.T, db *sql.DB) {
	t.Helper()
	var n int
	must(t, db.QueryRow(`SELECT count(*) FROM accounts,audit_events,operations
 WHERE accounts.id=7 AND username='tester' AND password_hash='synthetic' AND role='admin' AND disabled=0
 AND audit_events.id=2 AND actor='tester' AND action='scan' AND target='host' AND audit_events.result='ok' AND created_at=100
 AND operations.id='a' AND kind='scan' AND status='done' AND progress=100 AND operations.result='ok' AND updated_at=100`).Scan(&n))
	if n != 1 {
		t.Fatal("合成记录未保留")
	}
}

func backupFile(t *testing.T, dir, suffix string) string {
	t.Helper()
	names, err := filepath.Glob(filepath.Join(dir, "qishu.db.v1.*."+suffix))
	must(t, err)
	if len(names) != 1 {
		t.Fatalf("备份异常 %v", names)
	}
	return names[0]
}

func TestUpgrade(t *testing.T) {
	dir := oldDatabase(t)
	for range 2 {
		db, err := Open(t.Context(), dir)
		must(t, err)
		records(t, db)
		must(t, db.Close())
		v, err := Check(t.Context(), dir)
		must(t, err)
		if v != len(migrations) {
			t.Fatal(v)
		}
	}
	name := backupFile(t, dir, "bak")
	db, err := connect(name, true)
	must(t, err)
	defer db.Close()
	records(t, db)
	v, err := inspect(t.Context(), db)
	must(t, err)
	if v != 1 {
		t.Fatal(v)
	}
}

func TestInterruptedUpgrade(t *testing.T) {
	dir := oldDatabase(t)
	_, err := open(t.Context(), dir, []string{initial, "DELETE FROM accounts; SELECT * FROM absent;"})
	if err == nil || !strings.Contains(err.Error(), "已核验回滚") {
		t.Fatal(err)
	}
	backupFile(t, dir, "rolled-back")
	v, err := Check(t.Context(), dir)
	must(t, err)
	if v != 1 {
		t.Fatal(v)
	}
	db, err := Open(t.Context(), dir)
	must(t, err)
	defer db.Close()
	records(t, db)
}

func TestUncertainUpgrade(t *testing.T) {
	dir := oldDatabase(t)
	_, err := open(t.Context(), dir, []string{initial, "DROP TABLE accounts;"})
	if err == nil {
		t.Fatal("未拒绝结构异常")
	}
	path := backupFile(t, dir, "pending")
	db, err := connect(path, true)
	must(t, err)
	defer db.Close()
	records(t, db)
	if _, err = Open(t.Context(), dir); err == nil {
		t.Fatal("未阻止重试")
	}
}

func TestRejectUnsafe(t *testing.T) {
	for _, kind := range []string{"empty", "corrupt", "link", "hardlink", "mode", "journal", "future", "missing"} {
		t.Run(kind, func(t *testing.T) {
			dir := oldDatabase(t)
			path := filepath.Join(dir, "qishu.db")
			switch kind {
			case "empty":
				must(t, os.Truncate(path, 0))
			case "corrupt":
				must(t, os.WriteFile(path, []byte("damaged"), 0600))
			case "link":
				must(t, os.Rename(path, path+".orig"))
				must(t, os.Symlink(path+".orig", path))
			case "hardlink":
				must(t, os.Link(path, path+".orig"))
			case "mode":
				must(t, os.Chmod(path, 0644))
			case "journal":
				must(t, os.Symlink(path, path+"-journal"))
			case "missing":
				must(t, os.Rename(path, path+".orig"))
			case "future":
				db, err := connect(path, false)
				must(t, err)
				_, err = db.Exec("INSERT INTO schema_versions VALUES(99)")
				must(t, err)
				must(t, db.Close())
			}
			before, _ := os.ReadFile(path)
			if _, err := Check(t.Context(), dir); err == nil {
				t.Fatal("诊断误报成功")
			}
			if _, err := Open(t.Context(), dir); err == nil {
				t.Fatal("未阻止启动")
			}
			after, err := os.ReadFile(path)
			if !bytes.Equal(before, after) || (kind == "missing" && !os.IsNotExist(err)) {
				t.Fatal("原件被改写")
			}
		})
	}
}

func TestFreshStart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state ?#%")
	must(t, os.Mkdir(dir, 0700))
	if _, err := Check(t.Context(), dir); err == nil {
		t.Fatal("诊断不应初始化")
	}
	entries, err := os.ReadDir(dir)
	must(t, err)
	if len(entries) != 0 {
		t.Fatal("诊断改变目录")
	}
	for range 2 {
		db, err := Open(t.Context(), dir)
		must(t, err)
		var count int
		must(t, db.QueryRow("SELECT count(*) FROM accounts").Scan(&count))
		if count != 0 {
			t.Fatal("不应自动创建账户")
		}
		must(t, db.Close())
	}
	entries, err = os.ReadDir(dir)
	must(t, err)
	if len(entries) != 1 || entries[0].Name() != "qishu.db" {
		t.Fatal("空库初始化不应备份")
	}
}

func TestUpgradeFromChannels(t *testing.T) {
	dir := t.TempDir()
	old, err := open(t.Context(), dir, migrations[:8])
	must(t, err)
	_, err = old.Exec(`
INSERT INTO channels VALUES(3,'webhook',1,'synthetic');
INSERT INTO deliveries VALUES(5,123,'webhook','failed','timeout');
INSERT INTO delivery_instances VALUES(5,3,1);`)
	must(t, err)
	must(t, old.Close())

	db, err := Open(t.Context(), dir)
	must(t, err)
	defer db.Close()
	var n int
	must(t, db.QueryRow(`SELECT count(*) FROM channels c
JOIN delivery_instances i ON i.instance=c.id JOIN deliveries d ON d.id=i.delivery_id
WHERE c.id=3 AND c.kind='webhook' AND c.enabled=1 AND c.config='synthetic'
AND d.id=5 AND d.created_at=123 AND d.channel='webhook' AND d.result='failed'
AND d.reason='timeout' AND i.trial=1 AND NOT EXISTS (SELECT 1 FROM task_runs)`).Scan(&n))
	if n != 1 {
		t.Fatal("升级未保留渠道和试发记录，或执行摘要未正确初始化")
	}
}

func TestUpgradeMessageChannels(t *testing.T) {
	for _, version := range []int{10, 11} {
		t.Run(fmt.Sprintf("v%d", version), func(t *testing.T) {
			dir := t.TempDir()
			old, err := open(t.Context(), dir, migrations[:version])
			must(t, err)
			const layout = `[{"id":"tasks","width":"half","visibility":"shown"},{"id":"monitor","width":"half","visibility":"hidden"},{"id":"favorites","width":"full","visibility":"shown"}]`
			if version == 11 {
				_, err = old.Exec("INSERT INTO accounts VALUES(1,'owner','synthetic','admin',0)")
				must(t, err)
				_, err = old.Exec("INSERT INTO dashboard_layouts VALUES(1,?)", layout)
			}
			must(t, err)
			_, err = old.Exec(`INSERT INTO channels VALUES(9,'smtp',1,'synthetic');
 DELETE FROM channels;
 INSERT INTO deliveries VALUES(5,123,'smtp','suppressed',''),(20,124,'smtp','failed','timeout');
 DELETE FROM deliveries WHERE id=20;
 INSERT INTO delivery_instances VALUES(5,9,0);
 INSERT INTO alert_details VALUES(5,'summary','pending','');`)
			must(t, err)
			must(t, old.Close())
			db, err := Open(t.Context(), dir)
			must(t, err)
			defer db.Close()
			var n int
			must(t, db.QueryRow(`SELECT count(*) FROM alert_details a JOIN delivery_instances i ON i.delivery_id=a.delivery JOIN deliveries d ON d.id=a.delivery WHERE d.id=5 AND a.phase='pending' AND a.summary='summary' AND i.instance=9`).Scan(&n))
			if n != 1 {
				t.Fatal("missing queue")
			}
			for sql, want := range map[string]int64{`INSERT INTO channels(kind,config) VALUES('bark','synthetic')`: 10, `INSERT INTO deliveries(created_at,channel,result,reason) VALUES(125,'bark','success','')`: 21} {
				r, err := db.Exec(sql)
				must(t, err)
				id, err := r.LastInsertId()
				must(t, err)
				if id != want {
					t.Fatal(id, want)
				}
			}
			var current int
			must(t, db.QueryRow("SELECT max(version) FROM schema_versions").Scan(&current))
			if current != len(migrations) {
				t.Fatalf("version = %d", current)
			}
			var got string
			must(t, db.QueryRow("SELECT coalesce((SELECT layout FROM dashboard_layouts WHERE account_id=1),'')").Scan(&got))
			if version == 11 && got != layout || version == 10 && got != "" {
				t.Fatalf("layout = %q", got)
			}
		})
	}
}

func TestSnapshotLargeHistory(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	db, _, err := OpenMetrics(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const ddl = "CREATE TABLE samples (point BLOB)"
	if _, err = db.Exec(ddl + "; WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<129) INSERT INTO samples SELECT zeroblob(1048576) FROM seq"); err != nil {
		t.Fatal(err)
	}
	f, err := Snapshot(t.Context(), db, dir, ddl)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if st, e := f.Stat(); e != nil || st.Size() <= 128<<20 {
		t.Fatal("short snapshot", e)
	}
	if _, e := os.Stat(f.Name()); !os.IsNotExist(e) {
		t.Fatal("linked snapshot")
	}
}
