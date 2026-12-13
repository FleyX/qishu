package config

import (
	"net/netip"
	"os"
	"slices"
)

type Access struct {
	Listen          string         `json:"listen"`
	TrustedNetworks []netip.Prefix `json:"trustedNetworks"`
	TrustedProxies  []netip.Prefix `json:"trustedProxies"`
}

func (c Config) Access() *Access {
	return &Access{c.Listen, append([]netip.Prefix{}, c.TrustedNetworks...), append([]netip.Prefix{}, c.TrustedProxies...)}
}

func (a *Access) Equal(b *Access) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Listen == b.Listen && slices.Equal(a.TrustedNetworks, b.TrustedNetworks) && slices.Equal(a.TrustedProxies, b.TrustedProxies)
}

func (a Access) Candidate(c Config) (Config, error) {
	if a.Listen == "" || a.TrustedNetworks == nil || a.TrustedProxies == nil {
		return c, InvalidPolicy
	}
	if a.Listen != c.Listen && os.Getenv("QISHU_LISTEN") != "" {
		return c, ReadOnly
	}
	c.Listen = a.Listen
	c.TrustedNetworks = append([]netip.Prefix(nil), a.TrustedNetworks...)
	c.TrustedProxies = append([]netip.Prefix(nil), a.TrustedProxies...)
	if c.validate() != nil {
		return c, InvalidPolicy
	}
	return c, nil
}

type Pending struct {
	ID      string  `json:"id"`
	Seconds int     `json:"seconds"`
	Access  *Access `json:"access"`
	Policy  Policy  `json:"policy"`
}
