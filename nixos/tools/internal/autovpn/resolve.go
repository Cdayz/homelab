package autovpn

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"time"
)

// Resolve answers A queries for host through the given plain-UDP DNS server.
func Resolve(ctx context.Context, server, host string) ([]netip.Addr, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	resolver := &net.Resolver{
		PreferGo: true,
		Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			dialer := &net.Dialer{Timeout: 3 * time.Second}
			return dialer.DialContext(ctx, network, server)
		},
	}
	addrs, err := resolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, fmt.Errorf("resolve %s via %s: %w", host, server, err)
	}
	out := make([]netip.Addr, 0, len(addrs))
	for _, addr := range addrs {
		if netAddr, ok := netip.AddrFromSlice(addr.IP); ok {
			out = append(out, netAddr)
		}
	}
	return out, nil
}
