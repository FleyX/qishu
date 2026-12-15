package network

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Reader struct {
	Status    func(context.Context) (Status, error)
	Listeners func(context.Context) ([]Listener, error)
}

type Status struct {
	Interfaces []Interface `json:"interfaces"`
	IPv4       *[]string   `json:"ipv4,omitempty"`
	IPv6       *[]string   `json:"ipv6,omitempty"`
	DNS        *[]string   `json:"dns,omitempty"`
}
type Interface struct {
	Index     int         `json:"index"`
	Name      string      `json:"name"`
	State     string      `json:"state,omitempty"`
	MAC       string      `json:"mac,omitempty"`
	MTU       int         `json:"mtu,omitempty"`
	Speed     int         `json:"speedMbps,omitempty"`
	Kind      string      `json:"kind,omitempty"`
	Master    string      `json:"master,omitempty"`
	Parent    string      `json:"parent,omitempty"`
	VLAN      *int        `json:"vlan,omitempty"`
	Addresses *[]string   `json:"addresses,omitempty"`
	Bytes     *[2]uint64  `json:"bytes,omitempty"`
	Errors    *[2]uint64  `json:"errors,omitempty"`
	Dropped   *[2]uint64  `json:"dropped,omitempty"`
	Rates     *[2]float64 `json:"rates,omitempty"`
}

type Listener struct {
	Protocol  string `json:"protocol"`
	Local     string `json:"local"`
	Processes string `json:"processes,omitempty"`
}

var unavailable = errors.New("network unavailable")

const limit = 1 << 20

func run(ctx context.Context, path string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = []string{"LC_ALL=C"}
	pipe, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil, unavailable
	}
	b, err := io.ReadAll(io.LimitReader(pipe, limit+1))
	pipe.Close()
	if cmd.Wait() != nil || err != nil || len(b) > limit {
		return nil, unavailable
	}
	return b, nil
}

func ReadListeners(ctx context.Context) ([]Listener, error) {
	b, err := run(ctx, "/usr/bin/ss", "-H", "-lntup")
	if err != nil {
		return nil, err
	}
	return parseListeners(string(b))
}

func parseListeners(raw string) ([]Listener, error) {
	out := []Listener{}
	for line := range strings.Lines(raw) {
		f := strings.Fields(line)
		if len(f) < 6 || (f[0] != "tcp" && f[0] != "udp") {
			return nil, unavailable
		}
		out = append(out, Listener{f[0], f[4], strings.Join(f[6:], " ")})
	}
	return out, nil
}

type counters struct{ Bytes, Errors, Dropped *uint64 }
type link struct {
	Index                            int    `json:"ifindex"`
	Name                             string `json:"ifname"`
	Address, Operstate, Master, Link string
	MTU                              int
	Peer                             int  `json:"link_index"`
	Namespace                        *int `json:"link_netnsid"`
	Info                             struct {
		Kind string          `json:"info_kind"`
		Data json.RawMessage `json:"info_data"`
	} `json:"linkinfo"`
	Stats64 struct{ RX, TX counters }
}

func pair(rx, tx *uint64) *[2]uint64 {
	if rx == nil || tx == nil {
		return nil
	}
	return &[2]uint64{*rx, *tx}
}

type baseline struct {
	at            time.Time
	name, mac     string
	bytes, latest [2]uint64
	rates         *[2]float64
}

type sampler struct {
	mu       sync.Mutex
	previous map[int]baseline
}

func New(mode string, listeners func(context.Context) ([]Listener, error)) Reader {
	if mode != "native" {
		return Reader{}
	}
	s := new(sampler)
	return Reader{s.read, listeners}
}

func (s *sampler) sample(links []link, now time.Time) []Interface {
	next := make(map[int]baseline, len(links))
	out := make([]Interface, 0, len(links))
	for _, l := range links {
		rx, tx := l.Stats64.RX, l.Stats64.TX
		n := Interface{
			Index: l.Index, Name: l.Name, State: l.Operstate, MAC: l.Address, MTU: l.MTU,
			Kind: l.Info.Kind, Master: l.Master, Parent: l.Link,
			Bytes: pair(rx.Bytes, tx.Bytes), Errors: pair(rx.Errors, tx.Errors),
			Dropped: pair(rx.Dropped, tx.Dropped),
		}
		if l.Peer > 0 && n.Parent == "" {
			n.Parent = "#" + strconv.Itoa(l.Peer)
		}
		if l.Namespace != nil {
			n.Parent += " (netns " + strconv.Itoa(*l.Namespace) + ")"
		}
		if n.Kind == "vlan" {
			var v struct{ ID *int }
			if json.Unmarshal(l.Info.Data, &v) == nil {
				n.VLAN = v.ID
			}
		}
		if n.Bytes != nil {
			old, ok := s.previous[n.Index]
			elapsed := now.Sub(old.at)
			current := baseline{at: now, name: n.Name, mac: n.MAC, bytes: *n.Bytes, latest: *n.Bytes}
			if ok && elapsed >= 0 && elapsed <= 15*time.Second && old.name == n.Name && old.mac == n.MAC && n.Bytes[0] >= old.latest[0] && n.Bytes[1] >= old.latest[1] {
				// 密集轮询共享速率，不移动差分起点，但每次都检查计数回退。
				if elapsed < time.Second {
					current = old
					current.latest = *n.Bytes
				} else {
					current.rates = &[2]float64{float64(n.Bytes[0]-old.bytes[0]) / elapsed.Seconds(), float64(n.Bytes[1]-old.bytes[1]) / elapsed.Seconds()}
				}
			}
			n.Rates = current.rates
			next[n.Index] = current
		}
		out = append(out, n)
	}
	s.previous = next
	return out
}

func (s *sampler) read(ctx context.Context) (Status, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var result Status
	const ip = "/usr/sbin/ip"
	s.mu.Lock()
	b, err := run(ctx, ip, "-j", "-d", "-s", "link", "show")
	var links []link
	if err != nil || json.Unmarshal(b, &links) != nil || links == nil {
		s.mu.Unlock()
		return result, unavailable
	}
	result.Interfaces = s.sample(links, time.Now())
	s.mu.Unlock()
	b, err = run(ctx, ip, "-j", "addr", "show")
	if err == nil {
		attachAddresses(result.Interfaces, b)
	}
	for i := range result.Interfaces {
		n := &result.Interfaces[i]
		if n.Index <= 0 || n.Name == "" || strings.Contains(n.Name, "/") || n.Name == "." || n.Name == ".." {
			return Status{}, unavailable
		}
		if b, err := os.ReadFile("/sys/class/net/" + n.Name + "/speed"); err == nil {
			if speed, e := strconv.Atoi(strings.TrimSpace(string(b))); e == nil && speed > 0 && speed < 4294967295 {
				n.Speed = speed
			}
		}
	}
	routes := func(family string) *[]string {
		b, err := run(ctx, ip, "-o", family, "route", "show", "table", "all")
		if err != nil {
			return nil
		}
		lines := []string{}
		for line := range strings.Lines(string(b)) {
			lines = append(lines, strings.TrimSpace(line))
		}
		return &lines
	}
	result.IPv4 = routes("-4")
	result.IPv6 = routes("-6")
	if f, err := os.Open("/etc/resolv.conf"); err == nil {
		defer f.Close()
		if b, e := io.ReadAll(io.LimitReader(f, limit+1)); e == nil && len(b) <= limit {
			result.DNS = dns(string(b))
		}
	}
	return result, nil
}

func dns(raw string) *[]string {
	values := []string{}
	for line := range strings.Lines(raw) {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] != "nameserver" {
			continue
		}
		if len(f) < 2 {
			return nil
		}
		if _, err := netip.ParseAddr(f[1]); err != nil {
			return nil
		}
		values = append(values, f[1])
	}
	return &values
}

func attachAddresses(devices []Interface, b []byte) {
	var rows []struct {
		Index     int    `json:"ifindex"`
		Name      string `json:"ifname"`
		Addresses []struct {
			Local  string
			Prefix *int `json:"prefixlen"`
		} `json:"addr_info"`
	}
	if json.Unmarshal(b, &rows) != nil {
		return
	}
	for _, r := range rows {
		for i, n := range devices {
			if r.Index != n.Index || r.Name != n.Name || r.Addresses == nil {
				continue
			}
			values := []string{}
			for _, a := range r.Addresses {
				if a.Prefix == nil || a.Local == "" {
					values = nil
					break
				}
				values = append(values, a.Local+"/"+strconv.Itoa(*a.Prefix))
			}
			if values != nil {
				devices[i].Addresses = &values
			}
		}
	}
}
