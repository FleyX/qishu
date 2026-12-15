package zfs

import (
	"context"
	"encoding/json"
	"os"
	"qishu/internal/modules/disks"
)

// 初始化没有所属池，所有池都必须检查，包括离线成员和辅助设备。
func Initialize(ctx context.Context, q disks.Initialization) disks.InitReport {
	return disks.Initialize(ctx, q, func(name string) string {
		if _, e := os.Stat("/sys/module/zfs"); os.IsNotExist(e) {
			return "absent"
		} else if e != nil {
			return ""
		}
		raw, e := invoke(ctx, poolTool, "status", "-j", "-p", "-P")
		if e != nil || !noOtherOwner(raw, topology{}, name, resolver(ctx, disks.New("native"), os.Readlink)) {
			return ""
		}
		return initializationTopology(raw)
	})
}

// 只绑定归属、拓扑和状态。分配量、时间、扫描进度会随正常业务变化。
type initializationNode struct {
	Name, State, Path, Class                     string
	GUID                                         string `json:"guid"`
	Pool                                         string `json:"pool_guid"`
	Kind                                         string `json:"vdev_type"`
	ID                                           string `json:"devid"`
	Vdevs, Logs, Special, Dedup, L2cache, Spares map[string]initializationNode
}

func initializationTopology(raw []byte) string {
	var doc struct{ Pools map[string]initializationNode }
	if json.Unmarshal(raw, &doc) != nil || doc.Pools == nil {
		return ""
	}
	return fingerprint(doc.Pools)
}
