package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"

	"qishu/internal/database/schema"
	"qishu/internal/modules/directories"
)

// 授权属于面板。读取前后都按随机版本核对，撤销后以相同路径重新授权也不能沿用旧请求。
func (s *Service) files(ctx context.Context, token string, f directories.Frame, e event) (directories.Result, error) {
	q := f.Query
	out := directories.Result{Code: "ok"}
	if q.Action == "roots" {
		rows, err := schema.New(s.db).FileRoots(ctx)
		if err != nil {
			return directories.Result{}, err
		}
		for _, row := range rows {
			var root directories.Root
			if json.Unmarshal([]byte(row.DefaultsJson), &root, json.RejectUnknownMembers(true)) != nil || root.Path != row.Path || root.Revision != row.Revision {
				return directories.Result{}, Invalid
			}
			root.DefaultIDs = ""
			out.Roots = append(out.Roots, root)
		}
		_, err = s.Observe(ctx, token, true)
		if err != nil {
			return directories.Result{}, err
		}
		return out, nil
	}
	check := func(db *schema.Queries) error {
		row, err := db.FileRoot(ctx, q.Path)
		if err == sql.ErrNoRows && q.Action == "grant" && q.Revision == "" {
			return nil
		}
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if err != nil || row.Revision != q.Revision || q.Revision == "" {
			return Forbidden
		}
		if q.Action == "browse" || q.Action == "search" {
			if row.Proof == "" || f.Query.Proof != "" && row.Proof != f.Query.Proof {
				return Forbidden
			}
			f.Query.Proof = row.Proof
		}
		return nil
	}
	var proof string
	if q.Action != "revoke" {
		if err := check(schema.New(s.db)); err != nil {
			return directories.Result{}, err
		}
		if _, err := s.Observe(ctx, token, true); err != nil {
			return directories.Result{}, err
		}
		if s.DirectoryOperation == nil {
			return directories.Result{Code: "unavailable"}, nil
		}
		if q.Action == "search" {
			var err error
			out, err = s.watchFiles(ctx, token, f, check)
			if err != nil {
				return directories.Result{}, err
			}
		} else {
			out = s.DirectoryOperation(ctx, f)
		}
		proof, out.Proof = out.Proof, ""
		if _, err := s.Observe(ctx, token, true); err != nil {
			return directories.Result{}, err
		}
		if q.Action == "browse" || q.Action == "search" {
			if err := check(schema.New(s.db)); err != nil {
				return directories.Result{}, err
			}
			return out, nil
		}
		if !q.Confirmed || out.Code != "ok" {
			return out, nil
		}
		if len(proof) != 64 || out.Next == nil {
			return directories.Result{}, Invalid
		}
	}
	// 撤销只依赖面板库，目标离线或身份已经改变也允许清除。
	s.fileMu.Lock()
	defer s.fileMu.Unlock()
	err := s.adminTx(ctx, token, e, true, func(db *schema.Queries) error {
		if err := check(db); err != nil {
			return err
		}
		if q.Revision != "" {
			if err := db.RemoveFileRoot(ctx, q.Path); err != nil {
				return err
			}
		}
		if q.Action == "revoke" {
			return nil
		}
		root := directories.Root{Path: q.Path, Revision: rand.Text(), User: q.User, Group: q.Group, Mode: q.Mode, FileMode: q.FileMode}
		root.DefaultIDs = fmt.Sprintf("%d:%d", out.Next.UID, out.Next.GID)
		raw, err := json.Marshal(root)
		if err != nil {
			return err
		}
		return db.AddFileRoot(ctx, schema.AddFileRootParams{Path: q.Path, Revision: root.Revision, Proof: proof, DefaultsJson: string(raw)})
	})
	return out, err
}

var errMissingDefaults = errors.New("需重新核对授权默认身份")

// 授权变更与单次写入串行。递归任务每处理一个对象就释放锁，允许撤权。
func (s *Service) bindFile(ctx context.Context, f *directories.Frame) error {
	q := &f.Query
	row, err := schema.New(s.db).FileRoot(ctx, q.Path)
	if err != nil || row.Revision != q.Revision || row.Proof == "" || q.Proof != "" && q.Proof != row.Proof {
		return Forbidden
	}
	q.Proof = row.Proof
	if q.Transfer() {
		dst, err := schema.New(s.db).FileRoot(ctx, q.DestinationRoot)
		if err != nil || dst.Revision != q.DestinationRevision || dst.Proof == "" || q.DestinationProof != "" && q.DestinationProof != dst.Proof {
			return Forbidden
		}
		q.DestinationProof = dst.Proof
	}
	if q.Action == "saveTextAs" || q.Action == "upload" || q.Action == "newFile" || q.Action == "newDirectory" {
		var root directories.Root
		if json.Unmarshal([]byte(row.DefaultsJson), &root, json.RejectUnknownMembers(true)) != nil || root.Path != row.Path || root.Revision != row.Revision {
			return Forbidden
		}
		if root.DefaultIDs == "" {
			return errMissingDefaults
		}
		q.User, q.Group, q.DefaultIDs, q.Mode = root.User, root.Group, root.DefaultIDs, root.Mode
		if q.Action == "upload" || q.Action == "newFile" || q.Action == "saveTextAs" {
			q.Mode = root.FileMode
		}
	}
	if !f.Valid() {
		return Invalid
	}
	return nil
}

func (s *Service) permissionStep(ctx context.Context, token string, f directories.Frame) directories.Result {
	if f.Query.FileWrite() {
		s.fileMu.Lock()
		defer s.fileMu.Unlock()
		if s.bindFile(ctx, &f) != nil {
			return directories.Result{}
		}
	}
	if _, err := s.Observe(ctx, token, true); err != nil || ctx.Err() != nil {
		return directories.Result{}
	}
	return s.DirectoryOperation(ctx, f)
}

// 搜索和复制期间只读复核，不延长会话，也不持有阻塞撤权的写锁。
func (s *Service) watchFiles(ctx context.Context, token string, f directories.Frame, check func(*schema.Queries) error) (directories.Result, error) {
	work, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan directories.Result, 1)
	go func() { done <- s.DirectoryOperation(work, f) }()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return directories.Result{}, ctx.Err()
		case r := <-done:
			return r, nil
		case <-ticker.C:
			if _, err := s.Observe(ctx, token, true); err != nil {
				return directories.Result{}, err
			}
			if err := check(schema.New(s.db)); err != nil {
				return directories.Result{}, err
			}
		}
	}
}
