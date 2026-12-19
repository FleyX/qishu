package auth

import (
	"context"
	"qishu/internal/database/schema"
	"qishu/internal/modules/tasks"
	"qishu/internal/modules/zfs"
)

func (s *Service) Snapshots(ctx context.Context, token string, read zfs.SnapshotReader) (out zfs.Snapshots, err error) {
	user, err := s.Observe(ctx, token, false)
	if err != nil {
		return out, err
	}

	admin := user.Role == "admin"
	db := schema.New(s.db)
	if admin {
		s.snapshotAction(token, "", false)
	}
	out, err = read(ctx)
	if err != nil {
		return out, err
	}
	if out.Mode == "native" && len(out.Items) > 0 {
		rows, err := db.SnapshotEvidence(ctx)
		if err != nil {
			return out, err
		}
		records := map[string]string{}
		for _, r := range rows {
			if old := records[r.Target]; old != "" && old != r.Action {
				records[r.Target] = "unknown"
			} else {
				records[r.Target] = r.Action
			}
		}
		out.Attribute(records, tasks.SnapshotOwner)
	}
	if _, err = s.Observe(ctx, token, admin); err != nil {
		return zfs.Snapshots{}, err
	}
	return out, err
}
