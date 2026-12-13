package monitor

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testHistory(t *testing.T, dir string) *Sampler {
	t.Helper()
	s := New("mock")
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	db, err := openHistory(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s.db = db
	return s
}

func TestHistoryTiers(t *testing.T) {
	dir := t.TempDir()
	s := testHistory(t, dir)
	const now = 500 * day
	ages := []int64{366 * day, 365 * day, 30 * day, 7 * day, day, day / 24, 60000, 0}
	for _, age := range ages {
		s.sample(now - age)
		if age > day/24 {
			s.sample(now - age + 5000)
		}
	}
	read := func(n int) []Historical {
		t.Helper()
		rows, err := s.History(t.Context(), 0, now)
		if err != nil || len(rows) != n {
			t.Fatalf("count %d want %d: %v", len(rows), n, err)
		}
		return rows
	}
	read(0)
	s.flush(now)
	s.db.Close()
	s = testHistory(t, dir)
	rows := read(7)
	for i, step := range []int64{3600000, 900000, 300000, 60000, 5000, 5000, 5000} {
		if rows[i].Step != step || rows[i].At != now-ages[i+1] {
			t.Fatal(i, rows[i])
		}
	}
	p := DefaultPolicy()
	p.Disabled = true
	p.Days = 1
	s.Configure(p)
	s.flush(now)
	read(4)
}

func TestHistoryDisableAndFailure(t *testing.T) {
	s := testHistory(t, t.TempDir())
	now := time.Now().UnixMilli()
	s.sample(now)
	s.flush(now)
	s.sample(now + 5000)
	p := DefaultPolicy()
	p.Disabled = true
	s.Configure(p)
	s.sample(now + 10000)
	s.flush(now + 10000)
	s.Configure(DefaultPolicy())
	s.sample(now + 15000)
	if _, err := s.db.Exec("PRAGMA query_only=ON"); err != nil {
		t.Fatal(err)
	}
	s.flush(now + 15000)
	if v, err := s.Read(t.Context()); err != nil || !v.HistoryFailed || len(v.Points) == 0 {
		t.Fatal(v, err)
	}
	if _, err := s.db.Exec("PRAGMA query_only=OFF"); err != nil {
		t.Fatal(err)
	}
	s.flush(now + 20000)
	rows, err := s.History(t.Context(), now, now+20000)
	if err != nil || s.failed || len(rows) != 2 || rows[1].At != now+15000 {
		t.Fatal(rows, err)
	}
}

func TestHistoryRejectUnsafe(t *testing.T) {
	for _, kind := range []string{"mode", "link", "hard", "journal", "unknown", "dir"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "metrics.db")
			s := testHistory(t, dir)
			s.db.Close()
			var err error
			switch kind {
			case "mode":
				err = os.Chmod(path, 0644)
			case "dir":
				err = os.Chmod(dir, 0755)
			case "hard":
				err = os.Link(path, path+".copy")
			case "journal":
				err = os.WriteFile(path+"-journal", nil, 0600)
			case "link":
				if err = os.Rename(path, path+".copy"); err == nil {
					err = os.Symlink(path+".copy", path)
				}
			case "unknown":
				err = os.WriteFile(path, []byte("unknown"), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			live := New("mock")
			defer live.StartHistory(dir)()
			if v, err := live.Read(t.Context()); err != nil || !v.HistoryFailed || len(v.Points) != 1 {
				t.Fatal(v, err)
			}
		})
	}
}
