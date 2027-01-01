//go:build linux

package wat

import (
	"errors"
	"net"

	"golang.org/x/net/bpf"
)

// NewRawIPIOPlain opens one GRE Plain socket. Clients follow the peer family,
// servers follow the bind address (empty defaults to IPv4). The kernel TCP
// tunnel continues to use the IPv4-only NewRawIPIOUnkeyed.
func NewRawIPIOPlain(server bool, peerIP, srcIP string, key []byte) (*RawIPIO, error) {
	addr := peerIP
	if server {
		addr = srcIP
	}
	ip := net.ParseIP(addr)
	if ip == nil || ip.To4() != nil {
		return NewRawIPIOUnkeyed(server, peerIP, srcIP, key)
	}
	bind := net.IPv6unspecified
	if srcIP != "" {
		bind = net.ParseIP(srcIP)
		if bind == nil || bind.To4() != nil {
			return nil, errors.New("wat: GRE Plain requires an IPv6 source for an IPv6 peer")
		}
	}
	if server {
		ip = nil
	} else if ip.IsUnspecified() {
		return nil, errors.New("wat: GRE Plain requires a specified IPv6 peer")
	}
	return openRawIPIO("ip6:47", bind, ip, true, true, server, key)
}

// Linux raw IPv6 sockets present the GRE payload at byte zero to both
// SO_ATTACH_FILTER and ReadFrom. The inner packet is still IPv4.
func rawIP6Filter(myInner uint32) []bpf.Instruction {
	return []bpf.Instruction{
		bpf.LoadAbsolute{Off: 0, Size: 4},
		bpf.JumpIf{Cond: bpf.JumpEqual, Val: 0x00000800, SkipFalse: 2},
		bpf.LoadAbsolute{Off: 4 + 16, Size: 4},
		bpf.JumpIf{Cond: bpf.JumpEqual, Val: myInner, SkipTrue: 1},
		bpf.RetConstant{Val: 0},
		bpf.RetConstant{Val: 0xffff},
	}
}

// ActiveLocalIP reports the direct GRE Plain client's bound source. Wildcard
// sockets let the kernel choose per route and have no fixed source to report.
func (r *RawIPIO) ActiveLocalIP() string {
	if !r.noKey || r.server {
		return ""
	}
	if a, ok := r.c.LocalAddr().(*net.IPAddr); ok && !a.IP.IsUnspecified() {
		return a.IP.String()
	}
	return ""
}
