package auth

import (
	"context"
	"crypto/sha256"
	"fmt"
	"path/filepath"
	"strings"

	"qishu/internal/database/schema"
	"qishu/internal/modules/directories"
)

func (s *Service) Directories(ctx context.Context, token, source, password, confirm string, q directories.Request) (out directories.Result, err error) {
	e := event{"?", "directoryRequest", "-"}
	defer s.failed(ctx, &e, &err)
	db := schema.New(s.db)
	a, err := s.account(ctx, db, token)
	if err != nil {
		return out, err
	}
	e.actor = a.Username
	if a.Role != "admin" {
		return out, Forbidden
	}
	if q.Action == "download" || q.Action == "upload" && q.Confirmed {
		return out, Invalid
	}
	if q.DestinationProof != "" || q.DefaultIDs != "" || q.Proof != "" || q.Discard || q.Step || q.Target != "" {
		return out, Invalid
	}
	if q.Confirmed && (q.Scope != "" || q.StrongDelete() || q.Action == "overwriteText") {
		if password == "" || confirm != q.FullPath() {
			return out, Confirmation
		}
		q.Target = confirm
	} else if password != "" || confirm != "" {
		return out, Invalid
	}
	if !q.Valid() {
		return out, Invalid
	}
	f := directories.Frame{Owner: fmt.Sprintf("%x", sha256.Sum256([]byte("directories:"+token))), Admin: a.Role == "admin", Query: q}
	e.action = "directory_" + q.Action
	e.target = fmt.Sprintf("%x", sha256.Sum256([]byte(q.FullPath())))[:16]
	s.mu.Lock()
	native := s.policy.Mode == "native"
	private := filepath.Clean(s.policy.DataDir)
	s.mu.Unlock()
	if q.Transfer() {
		if strings.HasPrefix(q.DestinationRoot+"/", private+"/") || strings.HasPrefix(private+"/", q.DestinationRoot+"/") {
			return out, Forbidden
		}
		e.target += fmt.Sprintf("/%x", sha256.Sum256([]byte(q.DestinationRoot+"/"+q.Destination)))[:17]
	}
	if !native {
		return directories.Result{Code: "unavailable"}, nil
	}
	if q.Action == "roots" || q.Action == "revoke" {
		return s.files(ctx, token, f, e)
	}
	if strings.HasPrefix(q.Path+"/", private+"/") || strings.HasPrefix(private+"/", q.Path+"/") {
		return out, Forbidden
	}
	if q.Action == "grant" || q.Action == "browse" || q.Action == "search" {
		return s.files(ctx, token, f, e)
	}
	if s.DirectoryOperation == nil {
		return directories.Result{Code: "unavailable"}, nil
	}
	if q.Target != "" {
		checked, verifyErr := s.verify(ctx, a.Username, password, source)
		if verifyErr != nil {
			return out, verifyErr
		}
		if checked != a {
			return out, Unauthorized
		}
		if q.Scope != "" {
			e.action = "directory_recursive"
		}
	}
	if q.FileWrite() {
		if q.Confirmed && !q.Transfer() {
			s.fileMu.Lock()
			defer s.fileMu.Unlock()
		}
		if err = s.bindFile(ctx, &f); err != nil {
			if err == errMissingDefaults {
				return directories.Result{Code: "identity"}, nil
			}
			return out, err
		}
	}
	if q.Ticket != "" {
		if err = s.record(ctx, db, e, "pending"); err != nil {
			return out, err
		}
	}
	if _, err = s.Observe(ctx, token, f.Admin); err != nil {
		return out, err
	}
	if q.Scope != "" && q.Target != "" {
		out = s.startPermissions(ctx, token, f, e)
		if out.Code == "queued" {
			if _, err = s.Observe(ctx, token, true); err != nil {
				return directories.Result{}, err
			}
			return out, nil
		}
	} else if q.Transfer() {
		check := func(*schema.Queries) error { current := f; return s.bindFile(ctx, &current) }
		out, err = s.watchFiles(ctx, token, f, check)
		if err == nil {
			err = check(db)
		}
		if err != nil {
			out = directories.Result{Code: "unknown"}
		}
	} else {
		out = s.DirectoryOperation(ctx, f)
	}
	if q.Ticket != "" {
		status := "failed"
		switch out.Code {
		case "ok":
			status = "success"
		case "sourceRemaining":
			status = "partial"
		case "unknown", "partial":
			status = out.Code
		}
		if s.record(context.WithoutCancel(ctx), db, e, status) != nil {
			out.Code = "unknown"
		}
	}
	if err != nil {
		return directories.Result{}, err
	}
	if _, err = s.Observe(ctx, token, f.Admin); err != nil {
		return directories.Result{}, err
	}
	if q.FileWrite() && !q.Confirmed {
		if err = s.bindFile(ctx, &f); err != nil {
			return directories.Result{}, err
		}
	}
	return out, nil
}
