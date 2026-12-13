package httpapi

import (
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"qishu/internal/config"
	"testing"
)

func TestDirectAccess(t *testing.T) {
	for _, tc := range []struct {
		ip    string
		allow bool
	}{
		{"127.0.0.1", true}, {"::1", true}, {"10.0.0.1", true}, {"172.31.255.255", true}, {"192.168.0.1", true}, {"::ffff:10.1.1.1", true}, {"fd00::1", true}, {"fe80::1%eth0", true},
		{"172.32.0.1", false}, {"169.254.1.1", false}, {"2001:db8::1", false}, {"::ffff:192.0.2.1", false},
	} {
		r := httptest.NewRequest("GET", "https://localhost/", nil)
		r.RemoteAddr = net.JoinHostPort(tc.ip, "80")
		r.Header.Set("Forwarded", "for=127.0.0.1")
		r.Header.Set("X-Real-IP", "127.0.0.1")
		r.Header.Set("X-Forwarded-For", "127.0.0.1")
		r.Header.Set("X-Forwarded-Proto", "http")
		w := httptest.NewRecorder()
		Access(config.Config{Mode: "native"}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if len(r.Header) != 0 || r.URL.Scheme != "https" || r.RemoteAddr != net.JoinHostPort(tc.ip, "80") {
				t.Error("trusted spoofed headers")
			}
			w.WriteHeader(204)
		})).ServeHTTP(w, r)
		if (w.Code == 204) != tc.allow {
			t.Error(tc.ip, w.Code)
		}
	}
}

func TestProxyAccess(t *testing.T) {
	c := config.Config{Mode: "native", TrustedProxies: []netip.Prefix{netip.MustParsePrefix("127.0.0.1/32")}, TrustedNetworks: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}}
	handler := Access(c, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.RemoteAddr != "192.0.2.2:0" || r.URL.Scheme != "https" || r.Header.Get("X-Forwarded-For") != "" {
			t.Error("incorrect forwarding")
		}
		w.WriteHeader(204)
	}))
	for _, tc := range []struct {
		peer, proto string
		ips         []string
	}{
		{"127.0.0.2", "https", []string{"192.0.2.2"}},
		{"127.0.0.1", "http", []string{"192.0.2.2"}},
		{"127.0.0.1", "https", nil},
		{"127.0.0.1", "https", []string{"10.0.0.1"}},
		{"127.0.0.1", "https", []string{"192.0.2.2, 10.0.0.1"}},
		{"127.0.0.1", "https", []string{"192.0.2.2", "10.0.0.1"}},
	} {
		r := httptest.NewRequest("GET", "http://localhost/", nil)
		r.RemoteAddr = tc.peer + ":8080"
		r.Header.Set("X-Forwarded-Proto", tc.proto)
		r.Header["X-Forwarded-For"] = tc.ips
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Error(tc, w.Code)
		}
	}
	backend := httptest.NewServer(handler)
	defer backend.Close()
	// 从不同的回环源地址直连后端，伪造完整代理头也不能通过。
	dialer := net.Dialer{LocalAddr: &net.TCPAddr{IP: net.IPv4(127, 0, 0, 2)}}
	direct := http.Client{Transport: &http.Transport{DialContext: dialer.DialContext}}
	defer direct.CloseIdleConnections()
	req, err := http.NewRequestWithContext(t.Context(), "GET", backend.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Forwarded-Proto", "https")
	req.Header.Set("X-Forwarded-For", "192.0.2.2")
	denied, err := direct.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	denied.Body.Close()
	if denied.StatusCode != 403 {
		t.Fatal(denied.Status)
	}
	target, err := url.Parse(backend.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httptest.NewTLSServer(&httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(target)
		r.Out.Header.Set("X-Forwarded-Proto", "https")
		r.Out.Header.Set("X-Forwarded-For", "192.0.2.2")
	}})
	defer proxy.Close()
	resp, err := proxy.Client().Get(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 204 {
		t.Fatal(resp.Status)
	}
}
