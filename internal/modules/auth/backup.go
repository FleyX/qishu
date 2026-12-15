package auth

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"qishu/internal/config"
	"qishu/internal/database/schema"
	"qishu/internal/modules/backup"
	"time"
)

type backupTrial struct {
	session, recipient, proof string
	expires                   time.Time
}

type BackupRequest struct {
	Action    string `json:"action"`
	Recipient string `json:"recipient"`
	Proof     string `json:"proof"`
	Password  string `json:"password"`
	History   bool   `json:"history"`
	File      string `json:"file"`
}

func (s *Service) Backup(ctx context.Context, token, source string, in BackupRequest, send func(backup.Result) error) (err error) {
	e := event{"?", "backup", "panel"}
	defer s.failed(ctx, &e, &err)
	user, err := s.Observe(ctx, token, true)
	if err != nil {
		return err
	}
	e.actor = user.Username
	switch in.Action {
	case "challenge", "activate", "list", "create", "check", "download":
		e.action = "backup_" + in.Action
	default:
		return Invalid
	}
	if !s.backupMu.TryLock() {
		return config.Conflict
	}
	defer s.backupMu.Unlock()
	authorize := func() error { _, err := s.Observe(ctx, token, true); return err }
	s.mu.Lock()
	dir := s.policy.DataDir
	s.mu.Unlock()
	out, err := backup.List(dir)
	if err != nil {
		return err
	}
	q := schema.New(s.db)
	if in.Action != "list" {
		if err = s.record(ctx, q, e, "pending"); err != nil {
			return err
		}
	}
	switch in.Action {
	case "challenge":
		if out.Recipient != "" {
			return config.Conflict
		}
		sample, proof, err := backup.Challenge(in.Recipient)
		if err != nil {
			return Invalid
		}
		s.backupTrial = backupTrial{digest(token), in.Recipient, proof, s.now().Add(2 * time.Minute)}
		out.Ciphertext = sample
	case "activate":
		t := s.backupTrial
		s.backupTrial = backupTrial{}
		if out.Recipient != "" || t.session != digest(token) || !s.now().Before(t.expires) || in.Proof != t.proof || in.Recipient != t.recipient {
			return Invalid
		}
		if _, err = s.verify(ctx, user.Username, in.Password, source); err != nil {
			return err
		}
		if err = backup.Activate(dir, in.Recipient, authorize); err != nil {
			return err
		}
		out, err = backup.List(dir)
	case "create":
		if out.Recipient == "" || in.Recipient != out.Recipient {
			return config.Conflict
		}
		err = func() error {
			var metrics *os.File
			if in.History {
				s.samplingMu.Lock()
				defer s.samplingMu.Unlock()
				if s.BackupMetrics == nil {
					return errors.New("监控历史不可用")
				}
				metrics, err = s.BackupMetrics(ctx, dir)
				if err != nil || metrics == nil {
					return errors.New("监控历史不可用")
				}
				defer metrics.Close()
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.closed || s.trial != nil {
				return config.Conflict
			}
			return backup.Create(ctx, s.policy, s.db, out.Recipient, metrics, authorize)
		}()
		if err != nil {
			notice, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if s.Notify(notice, "admin", "backup_create_failed") != nil {
				slog.Error("backup notification failed")
			}
			return err
		}
		out, err = backup.List(dir)
	case "check", "download":
		err = out.Check(ctx, dir, in.File, in.Action == "download")
		if out.Download != nil {
			defer out.Download.Close()
		}
	}
	if err != nil {
		return err
	}
	if err = authorize(); err != nil {
		return err
	}
	if err = send(out); err != nil {
		return err
	}
	if in.Action == "list" {
		return nil
	}
	result := "success"
	if out.Checked != nil && !*out.Checked {
		result = "failed"
	}
	return s.record(ctx, q, e, result)
}
