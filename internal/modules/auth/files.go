package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json/v2"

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
		if q.Action == "browse" {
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
		out = s.DirectoryOperation(ctx, f)
		proof, out.Proof = out.Proof, ""
		if _, err := s.Observe(ctx, token, true); err != nil {
			return directories.Result{}, err
		}
		if q.Action == "browse" {
			if err := check(schema.New(s.db)); err != nil {
				return directories.Result{}, err
			}
			return out, nil
		}
		if !q.Confirmed || out.Code != "ok" {
			return out, nil
		}
		if len(proof) != 64 {
			return directories.Result{}, Invalid
		}
	}
	// 撤销只依赖面板库，目标离线或身份已经改变也允许清除。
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
		raw, err := json.Marshal(root)
		if err != nil {
			return err
		}
		return db.AddFileRoot(ctx, schema.AddFileRootParams{Path: q.Path, Revision: root.Revision, Proof: proof, DefaultsJson: string(raw)})
	})
	return out, err
}
