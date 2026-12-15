package zfs

import (
	"context"
	"maps"
	"regexp"
	"strings"
)

type PoolFeatures struct {
	ID            string            `json:"id"`
	Compatibility string            `json:"compatibility"`
	States        map[string]string `json:"states"`
	Eligible      bool              `json:"eligible"`
}

var featureKey = regexp.MustCompile(`^[a-zA-Z0-9_.:-]+$`)

// 仅按本机 OpenZFS 公布的特性判断，不从发行版版本推断支持情况。
func parseFeatures(raw string) *PoolFeatures {
	f := &PoolFeatures{States: map[string]string{}}
	seen := map[string]bool{}
	supported, pending, unsupported := 0, false, false
	for line := range strings.SplitSeq(raw, "\n") {
		k, v, ok := strings.Cut(line, "\t")
		if !ok || seen[k] {
			return nil
		}
		seen[k] = true
		switch k {
		case "version":
			// OpenZFS 特性池显式返回短横线。缺行或数字版本不能据此执行升级。
			if v != "-" {
				return nil
			}
		case "guid":
			f.ID = v
		case "compatibility":
			f.Compatibility = v
		default:
			key, name, ok := strings.Cut(k, "@")
			if !ok {
				continue
			}
			if !featureKey.MatchString(name) || f.States[name] != "" {
				return nil
			}
			switch key {
			case "feature":
				if v != "active" && v != "enabled" && v != "disabled" {
					return nil
				}
				supported++
				pending = pending || v == "disabled"
				f.States[name] = v
			case "unsupported":
				unsupported = true
				f.States[name] = "unsupported"
			default:
				return nil
			}
		}
	}
	if !seen["version"] || !guid(f.ID) || f.Compatibility == "" || supported == 0 {
		return nil
	}
	f.Eligible = f.Compatibility == "off" && pending && !unsupported
	return f
}

func readFeatures(ctx context.Context, name string) *PoolFeatures {
	raw, e := deleteCommand(ctx, poolTool, "", "get", "-Hp", "-o", "property,value", "all", name)
	if e != nil {
		return nil
	}
	return parseFeatures(raw)
}

// 升级可能使特性直接进入 active。已经 active 的特性不得消失或退回。
func (f *PoolFeatures) upgraded(after *PoolFeatures) bool {
	return f != nil && f.Eligible && after != nil && f.ID == after.ID && after.Compatibility == "off" && maps.EqualFunc(f.States, after.States, func(old, current string) bool {
		return current == "active" || current == "enabled" && old != "active"
	})
}
