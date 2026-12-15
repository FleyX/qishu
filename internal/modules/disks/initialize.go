package disks

import (
	"context"
	"crypto/sha256"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

type Initialization struct {
	Name      string `json:"name"`
	Target    string `json:"target"`
	AllowWake bool   `json:"allowWake"`
	Confirmed bool   `json:"confirmed"`
	Ticket    string `json:"ticket"`
}
type InitReport struct {
	Code       string   `json:"code"`
	Ticket     string   `json:"ticket,omitempty"`
	Signatures []string `json:"signatures,omitempty"`
}

var initDigest = regexp.MustCompile("^[0-9a-f]{64}$")

func (q Initialization) Valid() bool {
	return physical.MatchString(q.Name) && len(q.Name) <= 64 && initDigest.MatchString(q.Target) && q.AllowWake && (q.Confirmed && initDigest.MatchString(q.Ticket) || !q.Confirmed && q.Ticket == "")
}

type signature struct {
	Type   string  `json:"type"`
	Offset string  `json:"offset"`
	UUID   *string `json:"uuid"`
}

func signatures(ctx context.Context, f *os.File) ([]signature, error) {
	cmd := exec.CommandContext(ctx, "/usr/sbin/wipefs", "--no-act", "--json", "--output", "TYPE,OFFSET,UUID", "/proc/self/fd/3")
	cmd.Env = []string{"LC_ALL=C", "PATH=/usr/sbin:/usr/bin"}
	cmd.ExtraFiles = []*os.File{f}
	var warnings warningFlag
	cmd.Stderr = &warnings
	pipe, e := cmd.StdoutPipe()
	if e != nil || cmd.Start() != nil {
		return nil, os.ErrInvalid
	}
	b, e := io.ReadAll(io.LimitReader(pipe, 4097))
	pipe.Close()
	wait := cmd.Wait()
	var doc struct {
		Signatures []signature `json:"signatures"`
	}
	if e != nil || wait != nil || bool(warnings) || len(b) > 4096 || json.Unmarshal(b, &doc, json.RejectUnknownMembers(true)) != nil || doc.Signatures == nil {
		return nil, os.ErrInvalid
	}
	return doc.Signatures, nil
}

type signatureMarker struct {
	Name, Kind, Magic, ID string
	Offset                int64
}

// 仅允许已知位置和字节，不把探测工具返回的任意偏移当作写入指令。
func markers(name string, start, size, sector int64, ss []signature) ([]signatureMarker, bool) {
	var out []signatureMarker
	for _, s := range ss {
		var magic string
		var off int64
		id := ""
		switch s.Type {
		case "gpt":
			magic = "EFI PART"
			off = sector
			if len(out) == 1 {
				off = size - sector
			}
		case "dos", "PMBR":
			magic = "\x55\xaa"
			off = 510
		case "ext2", "ext3", "ext4":
			magic = "\x53\xef"
			off = 1080
		case "xfs":
			magic = "XFSB"
		default:
			return nil, false
		}
		if s.Type == "xfs" || s.Type == "ext2" || s.Type == "ext3" || s.Type == "ext4" {
			if len(ss) != 1 || s.UUID == nil || !uuidPattern.MatchString(*s.UUID) {
				return nil, false
			}
			id = *s.UUID
		} else if start != 0 {
			return nil, false
		}
		if off < 0 || off+int64(len(magic)) > size || fmt.Sprintf("0x%x", off) != s.Offset {
			return nil, false
		}
		out = append(out, signatureMarker{name, s.Type, magic, id, start + off})
	}
	switch len(out) {
	case 0:
		return out, true
	case 1:
		return out, out[0].Kind == "dos" || out[0].ID != ""
	case 3:
		return out, out[0].Kind == "gpt" && out[1].Kind == "gpt" && out[2].Kind == "PMBR"
	}
	return nil, false
}

func initBinding(ctx context.Context, q Initialization, held int, ownership func(string) string) (Disk, string) {
	inv, e := New("native")(ctx, true)
	if e != nil || inv.Partial {
		return Disk{}, ""
	}
	for _, d := range inv.Items {
		if d.Name != q.Name || d.Fingerprint != q.Target || d.Identity != "known" || d.State != "online" || d.Capacity == nil || *d.Capacity > 1<<62 || len(d.Nodes) == 0 || len(d.Nodes) > 129 {
			continue
		}
		path := stablePath(d)
		if path == "" {
			break
		}
		for i, n := range d.Nodes {
			if i > 0 {
				base := "sys/block/" + d.Name + "/" + n.Name + "/"
				for _, field := range []string{"dev", "start", "size", "partition"} {
					value := read(os.DirFS("/"), base+field)
					if value == "" {
						return Disk{}, ""
					}
					path += "|" + value
				}
			}
			if n.Mounts == nil || len(*n.Mounts) != 0 || i == 0 && (n.Kind != "disk" || n.Name != d.Name || len(n.Targets) != len(d.Nodes)-1) || i > 0 && (n.Kind != "partition" || len(n.Targets) != 0) || !availableDevice(n.Name, held, held >= 0 || ownership == nil) {
				return Disk{}, ""
			}
		}
		proof, e := poolDevices(os.DirFS("/"), inv, map[string]bool{d.Name: true})
		if e != nil {
			break
		}
		pools := "member"
		if ownership != nil {
			pools = ownership(d.Name)
		}
		if pools == "" {
			break
		}
		b, e := json.Marshal(d)
		if e == nil {
			return d, fingerprint(path + proof + pools + string(b))
		}
	}
	return Disk{}, ""
}

func openInstance(d Disk, name string, flags int) *os.File {
	fd, e := unix.Open("/dev/"+name, flags|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if e != nil {
		return nil
	}
	f := os.NewFile(uintptr(fd), name)
	var st unix.Stat_t
	seq, e := unix.IoctlGetUint64(fd, unix.BLKGETDISKSEQ)
	if e != nil || strconv.FormatUint(seq, 10) != d.Sequence || unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFBLK || fmt.Sprintf("%d:%d", unix.Major(st.Rdev), unix.Minor(st.Rdev)) != read(os.DirFS("/"), "sys/class/block/"+name+"/dev") {
		f.Close()
		return nil
	}
	return f
}

func inspectDisk(ctx context.Context, d Disk, f *os.File) ([]signatureMarker, bool) {
	sector, e := unix.IoctlGetInt(int(f.Fd()), unix.BLKSSZGET)
	if e != nil || sector != 512 && sector != 4096 {
		return nil, false
	}
	size := int64(*d.Capacity)
	ss, e := signatures(ctx, f)
	table, ok := markers(d.Name, 0, size, int64(sector), ss)
	if e != nil || !ok || len(d.Nodes) > 1 && (len(table) == 0 || table[0].ID != "") {
		return nil, false
	}
	var out []signatureMarker
	for _, n := range d.Nodes[1:] {
		base := "sys/block/" + d.Name + "/" + n.Name + "/"
		start, e := strconv.ParseInt(read(os.DirFS("/"), base+"start"), 10, 54)
		length, err := strconv.ParseInt(read(os.DirFS("/"), base+"size"), 10, 54)
		if e != nil || err != nil || start <= 0 || length <= 0 || start+length > size/512 {
			return nil, false
		}
		part := openInstance(d, n.Name, unix.O_RDONLY)
		if part == nil {
			return nil, false
		}
		ss, e := signatures(ctx, part)
		part.Close()
		ms, ok := markers(n.Name, start*512, length*512, int64(sector), ss)
		if e != nil || !ok {
			return nil, false
		}
		out = append(out, ms...)
	}
	return append(out, table...), true
}

func matches(f *os.File, m signatureMarker) bool {
	b := make([]byte, len(m.Magic))
	_, e := f.ReadAt(b, m.Offset)
	return e == nil && string(b) == m.Magic
}
func Initialize(ctx context.Context, q Initialization, ownership func(string) string) InitReport {
	blocked := InitReport{Code: "blocked"}
	if ownership == nil || !q.Valid() || ctx.Err() != nil {
		return blocked
	}
	d, id := initBinding(ctx, q, -1, ownership)
	if id == "" {
		return blocked
	}
	flags := unix.O_RDONLY
	if q.Confirmed {
		flags = unix.O_RDWR
	}
	f := openInstance(d, d.Name, flags|unix.O_EXCL)
	if f == nil {
		return blocked
	}
	defer f.Close()
	ms, ok := inspectDisk(ctx, d, f)
	if !ok {
		return blocked
	}
	r := InitReport{Code: "preview"}
	for _, m := range ms {
		if m.ID != "" {
			v := Volume{Device: m.Name, id: m.ID, Type: m.Kind}
			tab, e := os.ReadFile("/etc/fstab")
			if e != nil {
				return blocked
			}
			v.config(string(tab))
			if v.Boot != "none" {
				return blocked
			}
		}
		if !matches(f, m) {
			return blocked
		}
		r.Signatures = append(r.Signatures, m.Name+" · "+m.Kind)
	}
	_, again := initBinding(ctx, q, int(f.Fd()), ownership)
	if again != id || ctx.Err() != nil {
		return blocked
	}
	if len(ms) == 0 {
		if len(d.Nodes) != 1 || q.Confirmed {
			return blocked
		}
		return InitReport{Code: "blank"}
	}
	version, ok := signatureVersion(f, int64(*d.Capacity), id, ms)
	if !ok {
		return blocked
	}
	r.Ticket = version
	if !q.Confirmed {
		return r
	}
	if q.Ticket != r.Ticket {
		return InitReport{Code: "changed"}
	}
	unknown := InitReport{Code: "unknown"}
	if !clearSignatures(ctx, f, ms) {
		return unknown
	}
	if len(d.Nodes) > 1 || ms[0].ID == "" {
		if unix.IoctlSetInt(int(f.Fd()), unix.BLKRRPART, 0) != nil {
			return unknown
		}
	}
	after, proof := initBinding(ctx, q, int(f.Fd()), ownership)
	if proof == "" || after.Sequence != d.Sequence || *after.Capacity != *d.Capacity || len(after.Nodes) != 1 {
		return unknown
	}
	if left, ok := inspectDisk(ctx, after, f); !ok || len(left) != 0 || ctx.Err() != nil {
		return unknown
	}
	return InitReport{Code: "complete"}
}

// 主备分区表的磁盘标识、条目和校验值也参与确认，避免相同分区名掩盖重建。
func signatureVersion(f *os.File, size int64, id string, ms []signatureMarker) (string, bool) {
	if size < 2<<20 {
		return "", false
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s%#v", id, ms)
	for _, offset := range []int64{0, size - (1 << 20)} {
		if _, e := io.CopyN(h, io.NewSectionReader(f, offset, 1<<20), 1<<20); e != nil {
			return "", false
		}
	}
	return fmt.Sprintf("%x", h.Sum(nil)), true
}

func clearSignatures(ctx context.Context, f *os.File, ms []signatureMarker) bool {
	for _, m := range ms {
		if !matches(f, m) {
			return false
		}
		if deadline, ok := ctx.Deadline(); ctx.Err() != nil || ok && !time.Now().Before(deadline) {
			return false
		}
		if _, e := f.WriteAt(make([]byte, len(m.Magic)), m.Offset); e != nil {
			return false
		}
	}
	if f.Sync() != nil {
		return false
	}
	for _, m := range ms {
		b := make([]byte, len(m.Magic))
		if _, e := f.ReadAt(b, m.Offset); e != nil || string(b) != string(make([]byte, len(b))) {
			return false
		}
	}
	return true
}

// 只接受稳定整盘链接的第一分区。沿用初始化的系统盘、裸盘句柄和分区范围复核，不打开写入描述符。
func PoolMember(ctx context.Context, name string) (string, string, func() bool) {
	inv, e := New("native")(ctx, true)
	if e == nil && !inv.Partial {
		for _, d := range inv.Items {
			if d.Name == name {
				disk, proof := initBinding(ctx, Initialization{Name: name, Target: d.Fingerprint}, -1, nil)
				if proof != "" {
					if path := stablePath(disk); path != "" {
						part := path + "-part1"
						if identity := memberPartition(disk, part); identity != "" {
							return part, fingerprint(proof + "|" + disk.Sequence + "|" + identity), func() bool {
								return SamePoolDisk(disk, path) && memberPartition(disk, part) == identity
							}
						}
					}
				}
			}
		}
	}
	return "", "", nil
}

// 核准后只读目标分区的链接和内核几何信息，避免重新枚举整机。
func memberPartition(d Disk, path string) string {
	link, err := deviceLink(path)
	if err != nil {
		return ""
	}
	f := os.DirFS("/")
	for _, n := range d.Nodes {
		if n.Kind != "partition" || link != "../../"+n.Name {
			continue
		}
		base := "sys/block/" + d.Name + "/" + n.Name + "/"
		dev, start, size := read(f, base+"dev"), read(f, base+"start"), read(f, base+"size")
		if dev != "" && start != "" && size != "" && read(f, base+"partition") == "1" {
			return link + "|" + dev + "|" + start + "|" + size
		}
	}
	return ""
}

// PoolCandidate 只读复用初始化的整盘证据，任何签名都阻断建池。
func PoolCandidate(ctx context.Context, q Initialization, ownership func(string) string) (Disk, string) {
	if !q.Valid() || q.Confirmed || ctx.Err() != nil {
		return Disk{}, ""
	}
	d, id := initBinding(ctx, q, -1, ownership)
	if id == "" || ReplacementPath(d) == "" {
		return Disk{}, ""
	}
	f := openInstance(d, d.Name, unix.O_RDONLY|unix.O_EXCL)
	if f == nil {
		return Disk{}, ""
	}
	defer f.Close()
	ms, ok := inspectDisk(ctx, d, f)
	if !ok || len(ms) != 0 {
		return Disk{}, ""
	}
	proof, ok := signatureVersion(f, int64(*d.Capacity), id, ms)
	_, again := initBinding(ctx, q, int(f.Fd()), ownership)
	if !ok || again != id || ctx.Err() != nil {
		return Disk{}, ""
	}
	return d, proof
}

// 建池后整盘已出现分区，只核对实例及稳定链接。
func SamePoolDisk(d Disk, path string) bool { return path != "" && stablePath(d) == path }
