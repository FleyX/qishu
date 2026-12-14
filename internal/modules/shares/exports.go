package shares

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/netip"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type Client struct {
	Address      string `json:"address"`
	Writable     bool   `json:"writable"`
	Async        bool   `json:"async"`
	NoRootSquash bool   `json:"noRootSquash"`
}
type Export struct {
	Path    string   `json:"path"`
	Clients []Client `json:"clients"`
}
type ExportChange struct {
	Export
	Version string `json:"version"`
}

var exportPath = regexp.MustCompile(`^(/[\p{L}\p{N}_-][\p{L}\p{N}_.-]*)+$`)

func network(s string) netip.Prefix {
	a, e := netip.ParseAddr(s)
	p := netip.PrefixFrom(a, a.BitLen())
	if e != nil {
		p, e = netip.ParsePrefix(s)
	}
	if e != nil || p.Bits() <= 0 || p != p.Masked() || p.Addr().Is4In6() || a.Zone() != "" || p.Addr().IsMulticast() || p.Addr().IsUnspecified() || p.String() != s && a.String() != s {
		return netip.Prefix{}
	}
	return p
}
func (x Export) valid() bool {
	if len(x.Path) > 256 || !exportPath.MatchString(x.Path) || filepath.Dir(x.Path) == "/" || len(x.Clients) > 32 {
		return false
	}
	var prefixes []netip.Prefix
	for _, c := range x.Clients {
		p := network(c.Address)
		if !p.IsValid() {
			return false
		}
		for _, prior := range prefixes {
			if prior.Overlaps(p) {
				return false
			}
		}
		prefixes = append(prefixes, p)
	}
	return true
}
func (q Request) validExport() bool {
	x := q.Export
	_, e := hex.DecodeString(x.Version)
	if e != nil || len(x.Version) != 64 || !x.valid() || !slices.Contains([]string{"exportCreate", "exportUpdate", "exportDelete"}, q.Action) || (q.Action == "exportDelete") != (len(x.Clients) == 0) {
		return false
	}
	if !q.Confirmed {
		return q.Ticket == "" && q.ConfirmTarget == ""
	}
	_, e = hex.DecodeString(q.Ticket)
	return e == nil && len(q.Ticket) == 64 && q.ConfirmTarget == x.Path
}
func (c Client) options() string {
	mode, sync, root := "ro", "sync", "root_squash"
	if c.Writable {
		mode = "rw"
	}
	if c.Async {
		sync = "async"
	}
	if c.NoRootSquash {
		root = "no_root_squash"
	}
	return mode + "," + sync + "," + root + ",subtree_check"
}
func renderExports(list []Export) string {
	if len(list) == 0 {
		return marker
	}
	var b strings.Builder
	for _, x := range list {
		fmt.Fprint(&b, x.Path)
		for _, c := range x.Clients {
			fmt.Fprintf(&b, " %s(%s)", c.Address, c.options())
		}
		b.WriteByte('\n')
	}
	body := b.String()
	return fmt.Sprintf("%s# SHA256 %x\n%s", marker, sha256.Sum256([]byte(body)), body)
}

// 只认能够按固定格式逐字节重建的受管内容。摘要用于发现手工改动，归属仍须核对文件元数据。
func parseManaged(raw string) ([]Export, bool) {
	var list []Export
	for line := range strings.Lines(raw) {
		if strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 2 || len(list) >= 64 {
			return nil, false
		}
		x := Export{Path: f[0]}
		for _, pair := range f[1:] {
			addr, opts, _ := strings.Cut(pair, "(")
			x.Clients = append(x.Clients, Client{addr, strings.HasPrefix(opts, "rw,"), strings.Contains(opts, ",async,"), strings.Contains(opts, ",no_root_squash,")})
		}
		if !x.valid() {
			return nil, false
		}
		list = append(list, x)
	}
	return list, raw == renderExports(list)
}

type exportKey struct{ Path, Address string }
type exportRules map[exportKey]string

// 仅发布可完整比较的规则。Debian 的 exportfs -s 用缺省项表示 subtree_check。
func effective(data string, live bool) (exportRules, bool) {
	out := exportRules{}
	for line := range strings.Lines(data) {
		line, _, _ = strings.Cut(line, "#")
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if len(fields) < 2 || !exportPath.MatchString(fields[0]) {
			return nil, false
		}
		for _, pair := range fields[1:] {
			addr, opts, ok := strings.Cut(pair, "(")
			k := exportKey{fields[0], addr}
			if !ok || !strings.HasSuffix(opts, ")") || !network(addr).IsValid() || out[k] != "" || len(out) >= 512 {
				return nil, false
			}
			values := [6]string{"ro", "sync", "root_squash", "no_subtree_check"}
			if live {
				values[3] = "subtree_check"
			}
			var seen [6]bool
			for _, o := range strings.Split(strings.TrimSuffix(opts, ")"), ",") {
				var i int
				switch o {
				case "ro", "rw":
					i = 0
				case "sync", "async":
					i = 1
				case "root_squash", "no_root_squash":
					i = 2
				case "subtree_check", "no_subtree_check":
					i = 3
				case "no_all_squash", "secure", "wdelay", "hide", "sec=sys":
					continue
				default:
					if strings.HasPrefix(o, "anonuid=") {
						i = 4
					} else if strings.HasPrefix(o, "anongid=") {
						i = 5
					} else {
						return nil, false
					}
				}
				if seen[i] {
					return nil, false
				}
				values[i] = o
				seen[i] = true
			}
			if live && (!seen[0] || !seen[1] || !seen[2]) {
				return nil, false
			}
			out[k] = strings.Join(values[:], ",")
		}
	}
	return out, true
}
func (rules exportRules) disjoint() bool {
	byPath := map[string][]netip.Prefix{}
	for k := range rules {
		p := network(k.Address)
		for _, prev := range byPath[k.Path] {
			if p.Overlaps(prev) {
				return false
			}
		}
		for path := range byPath {
			if nested(path, k.Path) {
				return false
			}
		}
		byPath[k.Path] = append(byPath[k.Path], p)
	}
	return true
}
func nested(a, b string) bool { return strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/") }
