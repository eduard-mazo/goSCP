// Package netinfo finds the addresses other devices can use to reach this
// machine, so the startup banner can print a URL that works from a phone or
// another PC instead of "localhost".
package netinfo

import (
	"net"
	"sort"
	"strings"
)

// Addr is one reachable address and the interface it belongs to.
type Addr struct {
	IP        net.IP
	Interface string // may be empty when found by the fallback probe
}

// virtualPrefixes are interfaces that exist only inside this host (container
// and VM bridges): other devices on the LAN cannot reach them.
var virtualPrefixes = []string{"docker", "br-", "veth", "virbr", "cni", "flannel", "vmnet", "vboxnet", "lxc", "lxd"}

// LANAddrs returns the non-loopback IPv4 addresses of every interface that is
// up, real (not a container/VM bridge) LAN-facing ones first.
//
// Android 11+ forbids apps (Termux included) from listing interfaces, so when
// that fails or finds nothing it falls back to asking the kernel which local
// address it would route outbound traffic from. That probe opens a UDP socket
// but sends no packet.
func LANAddrs() []Addr {
	var out []Addr
	ifaces, err := net.Interfaces()
	if err == nil {
		for _, ifc := range ifaces {
			if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 || isVirtual(ifc.Name) {
				continue
			}
			addrs, err := ifc.Addrs()
			if err != nil {
				continue
			}
			for _, a := range addrs {
				ipn, ok := a.(*net.IPNet)
				if !ok {
					continue
				}
				if ip := ipn.IP.To4(); ip != nil && usable(ip) {
					out = append(out, Addr{IP: ip, Interface: ifc.Name})
				}
			}
		}
	}
	if len(out) == 0 {
		if ip := outboundIP(); ip != nil {
			out = append(out, Addr{IP: ip})
		}
	}
	// Private LAN ranges (192.168/10/172.16) first: they are what a phone on
	// the same Wi-Fi will use. Keep interface order otherwise.
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].IP.IsPrivate() && !out[j].IP.IsPrivate()
	})
	return out
}

// usable rejects loopback, unspecified and link-local (169.254/16) addresses.
func usable(ip net.IP) bool {
	return !ip.IsLoopback() && !ip.IsUnspecified() && !ip.IsLinkLocalUnicast()
}

func isVirtual(name string) bool {
	for _, p := range virtualPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// outboundIP reports the local address the kernel would use to reach the
// internet. Connecting a UDP socket only selects a route; nothing is sent.
func outboundIP() net.IP {
	conn, err := net.Dial("udp4", "192.0.2.1:9") // TEST-NET-1, never routed anywhere real
	if err != nil {
		return nil
	}
	defer conn.Close()
	ua, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || ua.IP.To4() == nil || !usable(ua.IP) {
		return nil
	}
	return ua.IP.To4()
}

// IsWildcard reports whether host means "every interface".
func IsWildcard(host string) bool {
	return host == "" || host == "0.0.0.0" || host == "::" || host == "[::]"
}
