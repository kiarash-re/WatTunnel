package mgr

import (
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/JohnWatsoon/WatTunnel/internal/sysutil"
)

// The test token owns the listener ports, including when a fixed tunnel is
// testing against a temporary exit. A saved pool endpoint supplies only a host.
type carrierPeer struct {
	host   string
	family int // 0 for a token hostname, otherwise 4 or 6
}

func carrierPeerOf(endpoint string, family int, allowDNS bool) carrierPeer {
	endpoint = strings.TrimSpace(endpoint)
	host, port, err := net.SplitHostPort(endpoint)
	if err != nil {
		host = endpoint
		if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
			host = host[1 : len(host)-1]
		}
	} else if !isPortStr(port) || !intIn(port, 1, 65535) {
		return carrierPeer{}
	}
	if ip := net.ParseIP(host); ip != nil {
		f := 6
		if ip.To4() != nil {
			f = 4
		}
		if family == 0 || f == family {
			return carrierPeer{ip.String(), f}
		}
	} else if allowDNS && strings.Trim(strings.ToLower(host), "abcdefghijklmnopqrstuvwxyz0123456789.-_") == "" &&
		strings.Trim(host, "0123456789.") != "" {
		return carrierPeer{host, family}
	}
	return carrierPeer{}
}

func carrierSources(name string) []string {
	var sources []string
	add := func(raw string) {
		if ip, ok := sysutil.NormalizeSrcIP(raw); ok && ip != "" && !slices.Contains(sources, ip) {
			sources = append(sources, ip)
		}
	}
	add(NI.SrcIP)
	if name != "" {
		add(Cfg(name, "src-ip"))
		for s := range strings.SplitSeq(Cfg(name, "src-pool"), ",") {
			add(s)
		}
	}
	return sources
}

func (p carrierPeer) accepts(car, src string) bool {
	if p.host == "" || IsRawCarrier(car) && net.ParseIP(p.host) == nil {
		return false
	}
	if src == "" {
		return p.family != 6 || carrierIPv6(car)
	}
	ip := net.ParseIP(src)
	if ip == nil {
		return false
	}
	is6 := ip.To4() == nil
	return (p.family == 0 || (p.family == 6) == is6) && (!is6 || carrierIPv6(car))
}

// Older tests build the rows directly from the token. Bind their first
// compatible source without changing the address they will apply.
func carrierProbeSource(v variant) string {
	if v.Kind != "d" {
		return ""
	}
	peer := carrierPeerOf(v.Peer, 0, true)
	if v.Src != "" {
		if ip, ok := sysutil.NormalizeSrcIP(v.Src); ok && peer.accepts(v.Car, ip) {
			return ip
		}
		return ""
	}
	for _, src := range carrierSources(atTunnel) {
		if peer.accepts(v.Car, src) {
			return src
		}
	}
	return ""
}

// apiJobCtl accepts at most 96 bytes for skip. For two long IPv6 literals
// keep both IPs and identify the specific variant by its plan row.
func matrixRouteLabel(v variant, host string, index int) string {
	src := orStr(v.Src, "auto")
	number := " #" + strconv.Itoa(index) + " "
	label := v.Label + " ·" + number + src + " → " + v.Peer
	if len(label) <= 96 {
		return label
	}
	prefix := trunc(v.Car, 7) + number + src + "→"
	return prefix + trunc(host, 96-len(prefix))
}

// carrierRoutes expands only direct probes. Normal reports keep one route
// per row in source preference order. A matrix is diagnostic and each route
// needs its own label for progress, skip controls and results.
func carrierRoutes(name string, vs []variant, matrix bool) []variant {
	sources := carrierSources(name)
	if len(sources) == 0 {
		sources = []string{""} // let the kernel choose
	}
	var peers []carrierPeer
	add := func(p carrierPeer) {
		if p.host != "" && !slices.Contains(peers, p) {
			peers = append(peers, p)
		}
	}
	for ep := range strings.SplitSeq(Cfg(name, "peer-pool"), ",") {
		add(carrierPeerOf(ep, 0, false))
	}
	pool := len(peers) > 0
	hasFamily := func(family int) bool {
		return slices.ContainsFunc(peers, func(p carrierPeer) bool { return p.family == family })
	}
	if !hasFamily(4) {
		add(carrierPeerOf(Cfg(name, "peer-v4"), 4, true))
	}
	if !hasFamily(6) {
		add(carrierPeerOf(Cfg(name, "peer-v6"), 6, true))
	}
	out := make([]variant, 0, len(vs))
variants:
	for _, v := range vs {
		if v.Kind != "d" {
			out = append(out, v)
			continue
		}
		_, port := SplitHP(v.Peer)
		if IsRawCarrier(v.Car) {
			port = ""
		} else if !isPortStr(port) || !intIn(port, 1, 65535) {
			continue
		}
		targets := peers
		if !pool {
			base := carrierPeerOf(v.Peer, 0, true)
			if !hasFamily(base.family) {
				targets = append(targets, base)
			}
		}
		for _, src := range sources {
			for _, p := range targets {
				if !p.accepts(v.Car, src) {
					continue
				}
				row := v
				row.Src, row.Peer = src, JoinHP(p.host, port)
				if matrix {
					row.Label = matrixRouteLabel(row, p.host, len(out)+1)
				}
				out = append(out, row)
				if !matrix {
					continue variants
				}
			}
		}
	}
	return out
}

// A reverse client listens on the entry. Only the disposable companion can
// be retargeted. A live, unpaired exit has no management channel for this.
func reportReverseRoutes(rows []variant, sources []string, matrix bool) []variant {
	if len(sources) == 0 {
		return rows
	}
	var out []variant
	for _, v := range rows {
		if v.Kind != "r" || v.Car == "icmp" {
			out = append(out, v)
		}
	}
	for _, src := range sources {
		for _, v := range rows {
			if v.Kind != "r" || v.Car == "icmp" || !isRpool(v.Car) {
				continue
			}
			v.Src = src
			if matrix {
				v.Label += " · entry " + src
			}
			out = append(out, v)
		}
		if !matrix {
			break
		}
	}
	return out
}
