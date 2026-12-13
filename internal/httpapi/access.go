package httpapi

import (
	"net/http"
	"net/netip"
	"qishu/internal/config"
	"strings"
)

func contains(networks []netip.Prefix, ip netip.Addr) bool {
	for _, p := range networks {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

func allowed(networks []netip.Prefix, ip netip.Addr) bool {
	if networks != nil {
		return contains(networks, ip)
	}
	return ip.IsLoopback() || ip.IsPrivate() || (ip.Is6() && ip.IsLinkLocalUnicast())
}

func client(c config.Config, r *http.Request) (netip.AddrPort, bool) {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.AddrPort{}, false
	}
	ip := peer.Addr().WithZone("").Unmap()
	if c.Mode == "mock" {
		return peer, ip.IsLoopback()
	}
	if len(c.TrustedProxies) == 0 {
		return peer, r.TLS != nil && allowed(c.TrustedNetworks, ip)
	}

	// 只接收最后一跳重写的单值，拒绝拼接链和重复头。
	proto, forwarded := r.Header.Values("X-Forwarded-Proto"), r.Header.Values("X-Forwarded-For")
	if !contains(c.TrustedProxies, ip) || len(proto) != 1 || proto[0] != "https" || len(forwarded) != 1 {
		return netip.AddrPort{}, false
	}
	ip, err = netip.ParseAddr(forwarded[0])
	if err != nil || ip.Zone() != "" {
		return netip.AddrPort{}, false
	}
	ip = ip.Unmap()
	return netip.AddrPortFrom(ip, 0), allowed(c.TrustedNetworks, ip)
}

func Access(c config.Config, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		addr, ok := client(c, r)
		if !ok {
			failure(w, http.StatusForbidden, "forbidden")
			return
		}
		for name := range r.Header {
			if name == "Forwarded" || name == "X-Real-Ip" || strings.HasPrefix(name, "X-Forwarded-") {
				delete(r.Header, name)
			}
		}
		r.RemoteAddr = addr.String()
		if c.Mode == "native" {
			r.URL.Scheme = "https"
		} else {
			r.URL.Scheme = "http"
		}
		next.ServeHTTP(w, r)
	})
}

func DirectAllowed(c config.Config, ip netip.Addr) bool {
	if c.Mode == "mock" {
		return ip.IsLoopback()
	}
	return len(c.TrustedProxies) == 0 && allowed(c.TrustedNetworks, ip)
}
