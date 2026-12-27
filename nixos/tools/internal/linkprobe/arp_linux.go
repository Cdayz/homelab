//go:build linux

package linkprobe

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"time"

	"github.com/mdlayher/arp"
)

// ErrNotIPv4 is returned for targets that have no IPv4 address.
var ErrNotIPv4 = errors.New("target is not an IPv4 address")

// ARPPinger resolves addresses over a raw packet socket on one interface.
type ARPPinger struct {
	client *arp.Client
}

// DialARPPinger binds a raw ARP socket to the interface.
func DialARPPinger(interfaceName string) (*ARPPinger, error) {
	ifi, err := net.InterfaceByName(interfaceName)
	if err != nil {
		return nil, fmt.Errorf("interface %q: %w", interfaceName, err)
	}
	client, err := arp.Dial(ifi)
	if err != nil {
		return nil, fmt.Errorf("dial arp on %q: %w", interfaceName, err)
	}
	return &ARPPinger{client: client}, nil
}

// Resolve implements Pinger.
func (a *ARPPinger) Resolve(ip net.IP, timeout time.Duration) (net.HardwareAddr, time.Duration, error) {
	ip4 := ip.To4()
	if ip4 == nil {
		return nil, 0, fmt.Errorf("%s: %w", ip, ErrNotIPv4)
	}
	addr := netip.AddrFrom4([4]byte(ip4))
	if err := a.client.SetDeadline(time.Now().Add(timeout)); err != nil {
		return nil, 0, fmt.Errorf("set deadline: %w", err)
	}
	start := time.Now()
	hw, err := a.client.Resolve(addr)
	if err != nil {
		return nil, 0, err
	}
	return hw, time.Since(start), nil
}
