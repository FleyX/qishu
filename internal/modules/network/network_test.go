package network

import (
	"encoding/json"
	"testing"
	"time"
)

func TestTopologyAndRates(t *testing.T) {
	var links []link
	err := json.Unmarshal([]byte(`[
 {"ifindex":1,"ifname":"br0","linkinfo":{"info_kind":"bridge"}},
 {"ifindex":2,"ifname":"bond0","master":"br0","linkinfo":{"info_kind":"bond"}},
 {"ifindex":3,"ifname":"vlan7","link":"bond0","linkinfo":{"info_kind":"vlan","info_data":{"id":7}}},
 {"ifindex":4,"ifname":"veth0","link_index":5,"link_netnsid":0,"linkinfo":{"info_kind":"veth"},"stats64":{"rx":{"bytes":100,"errors":0,"dropped":1},"tx":{"bytes":50,"errors":1,"dropped":0}}}
 ]`), &links)
	if err != nil {
		t.Fatal(err)
	}
	s := new(sampler)
	at := time.Unix(100, 0)
	rows := s.sample(links, at)
	attachAddresses(rows, []byte(`[{"ifindex":3,"ifname":"vlan7","addr_info":[{"local":"192.0.2.1","prefixlen":24},{"local":"2001:db8::1","prefixlen":64}]}]`))
	if rows[0].Bytes != nil || rows[0].Kind != "bridge" || rows[1].Master != "br0" || rows[2].Parent != "bond0" || *rows[2].VLAN != 7 || (*rows[2].Addresses)[1] != "2001:db8::1/64" || rows[3].Parent != "#5 (netns 0)" || rows[3].Rates != nil || rows[3].Dropped[0] != 1 || rows[3].Errors[0] != 0 {
		t.Fatal(rows)
	}
	*links[3].Stats64.RX.Bytes = 200
	if rates := s.sample(links, at.Add(5*time.Second))[3].Rates; rates == nil || *rates != [2]float64{20, 0} {
		t.Fatal(rates)
	}
	*links[3].Stats64.TX.Bytes = 1
	if s.sample(links, at.Add(10*time.Second))[3].Rates != nil || s.sample(links, at.Add(time.Minute))[3].Rates != nil {
		t.Fatal("reset or stale baseline")
	}
}
func TestDNSAndListeners(t *testing.T) {
	if dns("nameserver bad") != nil || len(*dns("search example\nnameserver 192.0.2.1\nnameserver 2001:db8::1")) != 2 {
		t.Fatal("dns")
	}
	rows, err := parseListeners("tcp LISTEN 0 64 [::]:1234 [::]:* users:((\"demo\",pid=10,fd=3))\nudp UNCONN 0 0 *:53 *:*\n")
	if err != nil || len(rows) != 2 || rows[0].Local != "[::]:1234" || rows[0].Processes == "" || rows[1].Processes != "" {
		t.Fatal(rows, err)
	}
	if _, err = parseListeners("tcp truncated"); err == nil {
		t.Fatal("truncated")
	}
}

func TestInterleavedPolls(t *testing.T) {
	var s sampler
	l := link{Index: 1, Name: "demo", Address: "aa"}
	poll := func(ms int, rx, tx uint64, want *[2]float64) {
		t.Helper()
		l.Stats64.RX.Bytes = &rx
		l.Stats64.TX.Bytes = &tx
		got := s.sample([]link{l}, time.UnixMilli(int64(ms)))[0].Rates
		if (got == nil) != (want == nil) || got != nil && *got != *want {
			t.Fatalf("unexpected rates at %d ms", ms)
		}
	}
	poll(0, 100, 100, nil)
	poll(200, 120, 110, nil)
	poll(5000, 200, 150, &[2]float64{20, 10})
	poll(5200, 250, 170, &[2]float64{20, 10})
	poll(10000, 400, 200, &[2]float64{40, 10})
	poll(10200, 450, 230, &[2]float64{40, 10})
	// 回退后仍高于差分起点，也必须清除旧速率。
	poll(10300, 440, 240, nil)
	poll(10400, 460, 250, nil)
	poll(11300, 470, 270, &[2]float64{30, 30})
	l.Address = "bb"
	poll(11400, 480, 280, nil)
	poll(12400, 490, 290, &[2]float64{10, 10})
	l.Stats64.TX.Bytes = nil
	if s.sample([]link{l}, time.UnixMilli(12500))[0].Rates != nil {
		t.Fatal("missing counter")
	}
	poll(12600, 500, 300, nil)
	poll(13600, 510, 310, &[2]float64{10, 10})
	poll(29000, 520, 320, nil)
}
