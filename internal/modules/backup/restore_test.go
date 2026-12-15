package backup

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"filippo.io/age"
)

func TestUnpackScope(t *testing.T) {
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	m := manifest{Version: 1, Host: "local", Recipient: id.Recipient().String(), CreatedAt: 1700000000000}
	m.Effective.Mode = "mock"
	for _, tc := range []struct {
		name, machine, extra string
		history, cut, ok     bool
	}{
		{"complete", "local", "", false, false, true},
		{"missingManifest", "local", "", false, false, false},
		{"missingDatabase", "local", "", false, false, false},
		{"missingHTTPS", "local", "", false, false, false},
		{"missingTaskDays", "local", "", false, false, false},
		{"nullNotificationDays", "local", "", false, false, false},
		{"invalidTaskDays", "local", "", false, false, false},
		{"invalidNotificationDays", "local", "", false, false, false},
		{"missingHistoryFlag", "local", "", false, false, false},
		{"foreign", "other", "", false, false, false},
		{"missingMetrics", "local", "", true, false, false},
		{"missingEnd", "local", "", false, true, false},
		{"duplicate", "local", "qishu.db", false, false, false},
		{"unknown", "local", "passwd", false, false, false},
		{"escape", "local", "../outside", false, false, false},
		{"unexpectedMetrics", "local", "metrics.db", false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m.History = tc.history
			m.HTTPS = tc.name == "missingHTTPS"
			raw, e := json.Marshal(m)
			if e != nil {
				t.Fatal(e)
			}
			switch tc.name {
			case "missingTaskDays":
				raw = bytes.Replace(raw, []byte(`"TaskDays":0,`), nil, 1)
			case "missingHistoryFlag":
				raw = bytes.Replace(raw, []byte(`"History":false,`), nil, 1)
			case "nullNotificationDays":
				raw = bytes.Replace(raw, []byte(`"NotificationDays":0`), []byte(`"NotificationDays":null`), 1)
			case "invalidTaskDays":
				raw = bytes.Replace(raw, []byte(`"TaskDays":0`), []byte(`"TaskDays":-1`), 1)
			case "invalidNotificationDays":
				raw = bytes.Replace(raw, []byte(`"NotificationDays":0`), []byte(`"NotificationDays":3651`), 1)
			}
			var plain, cipher bytes.Buffer
			tw := tar.NewWriter(&plain)
			for _, name := range []string{"manifest.json", "qishu.db", tc.extra} {
				if name == "" || name == "manifest.json" && tc.name == "missingManifest" || name == "qishu.db" && tc.name == "missingDatabase" {
					continue
				}
				if tw.WriteHeader(&tar.Header{Name: name, Mode: 0600, Size: int64(len(raw))}) != nil {
					t.Fatal(name)
				}
				if _, e = tw.Write(raw); e != nil {
					t.Fatal(e)
				}
			}
			if tw.Close() != nil {
				t.Fatal("tar")
			}
			if tc.cut {
				plain.Truncate(plain.Len() - 512)
			}
			w, e := age.Encrypt(&cipher, id.Recipient())
			if e != nil {
				t.Fatal(e)
			}
			if _, e = w.Write(plain.Bytes()); e != nil || w.Close() != nil {
				t.Fatal("age")
			}
			scope := "core"
			if tc.history {
				scope = "history"
			}
			file := filepath.Join(t.TempDir(), fmt.Sprintf("panel-%d-%s-%x.age", m.CreatedAt, scope, sha256.Sum256(cipher.Bytes())))
			if os.WriteFile(file, cipher.Bytes(), 0600) != nil {
				t.Fatal("fixture")
			}
			_, e = unpack(t.Context(), file, t.TempDir(), strings.NewReader(id.String()), tc.machine)
			if (e == nil) != tc.ok {
				t.Fatal(e)
			}
		})
	}
}
