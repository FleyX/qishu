// Package database 管理已通过启动校验的私密目录中的面板数据库。
package database

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"modernc.org/sqlite"
	"qishu/internal/config"
	"qishu/internal/database/schema"
)

//go:embed migrations/001.sql
var initial string

//go:embed migrations/002.sql
var indexes string

//go:embed migrations/003.sql
var sessions string

//go:embed migrations/004.sql
var navigation string

//go:embed migrations/005.sql
var sampling string

//go:embed migrations/006.sql
var retention string

//go:embed migrations/007.sql
var notifications string

//go:embed migrations/008.sql
var channels string

//go:embed migrations/009.sql
var taskRuns string

//go:embed migrations/010.sql
var alerts string

//go:embed migrations/011.sql
var dashboard string

//go:embed migrations/012.sql
var messageChannels string

//go:embed migrations/013.sql
var fileRoots string

var migrations = []string{initial, indexes, sessions, navigation, sampling, retention, notifications, channels, taskRuns, alerts, dashboard, messageChannels, fileRoots}

const hint = "请停服保留整个状态目录，用 qishu db-check 诊断，参见 docs/database.md"

func connect(path string, readonly bool) (*sql.DB, error) {
	mode := "rw"
	if readonly {
		mode = "ro"
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=" + mode + "&_txlock=exclusive&_pragma=foreign_keys(1)&_pragma=trusted_schema(0)"}
	db, err := sql.Open("sqlite", u.String())
	if err == nil {
		db.SetMaxOpenConns(1)
	}
	return db, err
}

func inspect(ctx context.Context, db schema.DBTX) (int, error) {
	var value string
	if db.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&value) != nil || value != "delete" {
		return 0, errors.New("无法读取 SQLite 库或日志模式异常")
	}
	if db.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&value) != nil || value != "ok" {
		return 0, errors.New("数据库完整性检查失败")
	}
	versions, err := schema.New(db).Versions(ctx)
	if err != nil || len(versions) == 0 || len(versions) > len(migrations) {
		return 0, errors.New("数据库版本未知")
	}
	// v12 重建渠道和投递表，按对象名称保留最后一次建表或建索引语句。
	definitions := map[string]string{}
	for i, v := range versions {
		if int64(i+1) != v {
			return 0, errors.New("数据库版本不连续")
		}
		for stmt := range strings.SplitSeq(migrations[i], ";") {
			if s := strings.TrimSpace(stmt); strings.HasPrefix(s, "CREATE ") {
				name, _, _ := strings.Cut(s, "(")
				definitions[strings.TrimSpace(name)] = s
			}
		}
	}
	expected := map[string]bool{}
	for _, stmt := range definitions {
		expected[stmt] = true
	}
	rows, err := db.QueryContext(ctx, "SELECT sql FROM sqlite_schema WHERE sql IS NOT NULL AND name NOT GLOB 'sqlite_*'")
	if err != nil {
		return 0, errors.New("无法读取数据库结构")
	}
	defer rows.Close()
	for rows.Next() {
		var stmt string
		if rows.Scan(&stmt) != nil || !expected[stmt] {
			return 0, errors.New("数据库结构未知")
		}
		delete(expected, stmt)
	}
	if rows.Err() != nil || len(expected) > 0 {
		return 0, errors.New("数据库结构不完整")
	}
	return len(versions), nil
}

func checkFiles(dir string, create bool) (*os.File, bool, error) {
	return privateFiles(dir, "qishu.db", create)
}

func privateFiles(dir, nameDB string, create bool) (*os.File, bool, error) {
	if dir == "" {
		return nil, false, errors.New("请指定 QISHU_DATA_DIR")
	}
	path := filepath.Join(dir, nameDB)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, false, errors.New("无法检查状态目录")
	}
	prior := false
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, nameDB+"-") || (strings.HasPrefix(name, nameDB+".") && strings.HasSuffix(name, ".pending")) {
			return nil, false, errors.New("发现 SQLite 伴随文件或未确认的升级，请人工核查")
		}
		if strings.HasPrefix(name, nameDB+".") {
			prior = true
		}
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) && create && !prior {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		return f, true, err
	}
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() == 0 {
		return nil, false, errors.New("请检查数据库存在、非空且为 0600 普通文件")
	}
	stat := info.Sys().(*syscall.Stat_t)
	if int(stat.Uid) != os.Getuid() || stat.Nlink != 1 {
		return nil, false, errors.New("请核对数据库属主和硬链接")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	// 在 SQLite 打开文件前排除 WAL，避免诊断时创建或修改伴随文件。
	var header [20]byte
	if _, err = f.ReadAt(header[:], 0); err != nil || string(header[:16]) != "SQLite format 3\x00" || header[18] != 1 || header[19] != 1 {
		f.Close()
		return nil, false, errors.New("SQLite 文件头损坏或日志模式不支持")
	}
	return f, false, nil
}

// OpenMetrics 仅在已校验的 Web 私密目录内打开独立库。
func OpenMetrics(dir string) (*sql.DB, bool, error) {
	if err := config.CheckStateDir(dir); err != nil {
		return nil, false, err
	}
	f, fresh, err := privateFiles(dir, "metrics.db", true)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	db, err := connect(f.Name(), false)
	return db, fresh, err
}

func Check(ctx context.Context, dir string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	f, _, err := checkFiles(dir, false)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	return verify(ctx, f.Name())
}

func verify(ctx context.Context, path string) (int, error) {
	db, err := connect(path, true)
	if err != nil {
		return 0, err
	}
	defer db.Close()
	return inspect(ctx, db)
}

// OpenExisting 供独立备份使用，不能顺带初始化或升级主库。
func OpenExisting(ctx context.Context, dir string) (*sql.DB, error) {
	f, _, err := checkFiles(dir, false)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	db, err := connect(f.Name(), false)
	if err != nil {
		return nil, err
	}
	if v, e := inspect(ctx, db); e != nil || v != len(migrations) {
		db.Close()
		return nil, errors.New("备份需要完整的当前版本主库")
	}
	return db, nil
}

func Open(ctx context.Context, dir string) (*sql.DB, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	db, err := open(ctx, dir, migrations)
	if err != nil {
		return nil, fmt.Errorf("%w。%s", err, hint)
	}
	return db, nil
}

func open(ctx context.Context, dir string, steps []string) (*sql.DB, error) {
	// 文件检查至最终备份标记之间也要串行，防止另一启动进程跳过未确认状态。
	lock, err := os.Open(dir)
	if err != nil {
		return nil, errors.New("无法打开状态目录")
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return nil, errors.New("无法独占状态目录，请检查是否正在升级")
	}
	f, empty, err := checkFiles(dir, true)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	db, err := connect(f.Name(), false)
	if err != nil {
		return nil, err
	}
	if err = migrate(ctx, db, f, empty, steps); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// Snapshot 在同一个 SQLite 事务内检查并分页复制，返回已解除目录链接的私密快照。
func Snapshot(ctx context.Context, db *sql.DB, dir, metricsSchema string) (*os.File, error) {
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var size int64
	if tx.QueryRowContext(ctx, "SELECT page_count*page_size FROM pragma_page_count(),pragma_page_size()").Scan(&size) != nil || size <= 0 {
		return nil, errors.New("数据库大小异常")
	}
	if metricsSchema == "" {
		v, err := inspect(ctx, tx)
		if err != nil || v != len(migrations) {
			return nil, errors.New("面板数据库检查失败")
		}
		// 在分页复制使用的同一读事务内检查，避免并发变更使检查和快照不一致。
		var ready bool
		if tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM accounts WHERE role='admin' AND disabled=0)
   AND NOT EXISTS(SELECT 1 FROM pragma_foreign_key_check)`).Scan(&ready) != nil || !ready {
			return nil, errors.New("面板快照缺少启用的管理员或外键检查失败")
		}
	} else {
		var stmt, ok string
		if tx.QueryRowContext(ctx, "SELECT coalesce(group_concat(sql),'') FROM sqlite_schema WHERE sql IS NOT NULL").Scan(&stmt) != nil || stmt != metricsSchema || tx.QueryRowContext(ctx, "PRAGMA integrity_check").Scan(&ok) != nil || ok != "ok" {
			return nil, errors.New("监控库检查失败")
		}
	}
	if err := config.CheckStateDir(dir); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(dir, ".snapshot-*")
	if err != nil {
		return nil, err
	}
	original, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	err = conn.Raw(func(raw any) error {
		b, e := raw.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		}).NewBackup((&url.URL{Scheme: "file", Path: f.Name(), RawQuery: "mode=rw"}).String())
		if e != nil {
			return e
		}
		for more := true; more && ctx.Err() == nil; {
			more, e = b.Step(128)
			if e != nil {
				break
			}
		}
		return errors.Join(e, b.Finish(), ctx.Err())
	})
	current, e := os.Lstat(f.Name())
	if e != nil || !os.SameFile(original, current) || os.Remove(f.Name()) != nil || err != nil || current.Size() != size || current.Mode() != 0600 || current.Sys().(*syscall.Stat_t).Nlink != 1 {
		f.Close()
		return nil, errors.Join(err, errors.New("数据库快照不完整"))
	}
	return f, nil
}

// PrepareRestore 只处理暂存副本，禁止在原库上迁移或清理。
func PrepareRestore(ctx context.Context, dir string) error {
	version, err := Check(ctx, dir)
	if err != nil || version != len(migrations) {
		return errors.New("恢复库结构不匹配")
	}
	db, err := Open(ctx, dir)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var ok int
	if tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM accounts WHERE role='admin' AND disabled=0) AND NOT EXISTS(SELECT 1 FROM pragma_foreign_key_check)").Scan(&ok) != nil || ok != 1 {
		return errors.New("请核对备份账户和关联记录")
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM sessions;
 DELETE FROM file_roots;
 UPDATE channels SET enabled=0;
 UPDATE alert_details SET phase='unknown' WHERE phase='pending';
 UPDATE operations SET status='unknown', result=CASE WHEN kind='scan' THEN 'unknown' ELSE result END WHERE status IN ('running','cancelling');
 INSERT INTO audit_events(actor,action,target,result,created_at) VALUES('local','restore','panel','success',unixepoch()*1000);`)
	if err != nil {
		return err
	}
	return tx.Commit()
}
