package tasks

import "qishu/internal/modules/zfs"

type Goal struct {
	Revision int64    `json:"revision"`
	Excluded bool     `json:"excluded"`
	Hours    [3]int64 `json:"hours"`
}

type GoalCheck struct {
	Kind  string `json:"kind"`
	At    int64  `json:"at"`
	State string `json:"state"`
}

func GoalIdentity(id zfs.PointIdentity) string {
	if id.PoolID == "" || id.GUID == "" || id.TXG == "" {
		return ""
	}
	return hash(id.PoolID + ":" + id.GUID + ":" + id.TXG)
}

func (r *Coverage) Evaluate(g Goal, enabledAt [3]int64, now int64) {
	r.Goal = g
	var drill int64
	for _, d := range r.Drills {
		if d.Current && d.Result == "verified" && d.Readable && d.At > 0 && d.End >= d.At {
			drill = max(drill, d.End)
		}
	}
	r.Checks = []GoalCheck{{Kind: "snapshot", At: r.Created}, {Kind: "offsite", At: r.Offsite}, {Kind: "drill", At: drill}}
	incomplete := [3]bool{false, r.offsitePartial, r.drillPartial}
	for i := range r.Checks {
		c := &r.Checks[i]
		switch {
		case r.Identity == "":
			c.State = "unknown"
		case g.Excluded:
			c.State = "excluded"
		case g.Hours[i] == 0:
			c.State = "disabled"
		case incomplete[i] || c.At < 0 || c.At > now:
			c.State = "unknown"
		case c.At == 0:
			// 完整清单中没有有效记录时，启用时间仅用于判断期限，不能当作成功证据。
			c.State = "missing"
			if enabledAt[i] > 0 && now-enabledAt[i] > g.Hours[i]*3600000 {
				c.State = "overdue"
			}
		case now-c.At > g.Hours[i]*3600000:
			c.State = "overdue"
		default:
			c.State = "met"
		}
	}
}
