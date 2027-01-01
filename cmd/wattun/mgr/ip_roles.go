package mgr

import (
	"fmt"
	"log"
	"maps"
	"net"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/JohnWatsoon/WatTunnel/cmd/wattun/panel"
)

func ValidateBindList(s string) (string, bool)      { return panel.NormalizeBind(s) }
func ValidateSrcPool(ips []string) ([]string, bool) { return panel.NormalizePool(ips) }
func ValidateSrcPoolMode(m string) bool             { return panel.ValidPoolMode(m) }

func tunnelIPs(name string) panel.TunnelIPConfig {
	v := panel.TunnelIPConfig{
		Bind:          Cfg(name, "bind"),
		SrcPool:       []string{},
		SrcPoolMode:   Cfg(name, "src-pool-mode"),
		SrcPoolSpread: Cfg(name, "src-pool-spread"),
		PeerPool:      []string{},
		PeerPoolMode:  Cfg(name, "peer-pool-mode"),
		PeerV4:        Cfg(name, "peer-v4"),
		PeerV6:        Cfg(name, "peer-v6"),
	}
	if pool := Cfg(name, "src-pool"); pool != "" {
		v.SrcPool = strings.Split(pool, ",")
	}
	if pool := Cfg(name, "peer-pool"); pool != "" {
		v.PeerPool = strings.Split(pool, ",")
	}
	if peer := strings.TrimSpace(Cfg(name, "peer")); peer != "" {
		first := strings.TrimSpace(strings.Split(peer, ",")[0])
		host, _, err := net.SplitHostPort(first)
		if err != nil {
			host = strings.Trim(first, "[]")
		}
		if ip := net.ParseIP(host); ip != nil {
			v.PeerIP = ip.String()
		}
	}
	return v
}

func ApplyTunnelIPConfig(name, bind string, srcPool []string, srcPoolMode, peerV4, peerV6 string) error {
	cur := tunnelIPs(name)
	return applyTunnelIPConfig(name, panel.TunnelIPConfig{
		Bind:          bind,
		SrcPool:       srcPool,
		SrcPoolMode:   srcPoolMode,
		SrcPoolSpread: cur.SrcPoolSpread,
		PeerIP:        cur.PeerIP,
		PeerPool:      cur.PeerPool,
		PeerPoolMode:  cur.PeerPoolMode,
		PeerV4:        peerV4,
		PeerV6:        peerV6,
	})
}

func ApplyFullTunnelIPConfig(name string, v panel.TunnelIPConfig) error {
	return applyTunnelIPConfig(name, v)
}

func replacePeerHost(curPeer, newIP string) string {
	curPeer = strings.TrimSpace(curPeer)
	if curPeer == "" || newIP == "" {
		return curPeer
	}
	first, rest, more := strings.Cut(curPeer, ",")
	if more {
		return replacePeerHost(first, newIP) + "," + rest
	}
	if _, port, err := net.SplitHostPort(first); err == nil && port != "" {
		return net.JoinHostPort(newIP, port)
	}
	return newIP
}

func applyTunnelIPConfig(name string, v panel.TunnelIPConfig) error {
	if name == "" || name == "." || name == ".." || filepath.Base(name) != name || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("invalid tunnel name")
	}
	if err := v.Normalize(); err != nil {
		return err
	}
	if !fileExists(filepath.Join(P.Conf, name+".yml")) {
		return fmt.Errorf("no such tunnel %s", name)
	}
	items := [][2]string{
		{"bind", v.Bind},
		{"src-pool", strings.Join(v.SrcPool, ",")},
		{"src-pool-mode", v.SrcPoolMode},
		{"src-pool-spread", v.SrcPoolSpread},
		{"peer-pool", strings.Join(v.PeerPool, ",")},
		{"peer-pool-mode", v.PeerPoolMode},
		{"peer-v4", v.PeerV4},
		{"peer-v6", v.PeerV6},
	}
	if v.PeerIP != "" && Cfg(name, "reverse") != "true" {
		if curPeer := Cfg(name, "peer"); curPeer != "" {
			nextPeer := replacePeerHost(curPeer, v.PeerIP)
			if Cfg(name, "carrier") == "gre-plain" {
				nextPeer = v.PeerIP
				if src := Cfg(name, "src-ip"); src != "" && isIPv6(src) != isIPv6(nextPeer) {
					items = append(items, [2]string{"src-ip", ""})
				}
			}
			if nextPeer != "" && nextPeer != curPeer {
				items = append(items, [2]string{"peer", nextPeer})
			}
		}
	}
	if v.ReverseSrcIP != nil {
		items = append(items, [2]string{"src-ip", *v.ReverseSrcIP})
	}
	peerChanged := false
	for _, item := range items {
		k, val := item[0], item[1]
		if Cfg(name, k) == val {
			continue
		}
		var err error
		if val == "" {
			err = UnsetValue(name, k)
		} else {
			err = SetValue(name, k, val)
		}
		if err != nil {
			return err
		}
		if k == "peer" {
			peerChanged = true
		}
	}
	if peerChanged {
		ip6Tidy(name)
	}
	// Use the pairing while it is still up, before RestartFamily. A remote
	// outage must not make apiNew delete a successfully created tunnel.
	if note, err := SyncReverseSrcPool(name); err != nil {
		log.Printf("%s: IP settings saved locally, but reverse peers could not be synced to the exit server: %v", name, err)
	} else if note != "" {
		log.Printf("%s: %s", name, note)
	}
	return nil
}

func init() {
	panel.RegisterTunnelIPConfig(tunnelIPs, func(name string, v panel.TunnelIPConfig) error {
		if err := applyTunnelIPConfig(name, v); err != nil {
			return err
		}
		return RestartFamily(name)
	})
}

var (
	ipRolesKharejCall = KharejCall
	ipRolesOwnIP      = OwnPublicIP
	ipRolesTwin       = func(name string, names []string) string {
		// KharejTwin guesses the local name when there is no pairing.
		if !IsPaired(name) {
			return ""
		}
		return KharejTwin(name, names)
	}
)

func reverseSources(name string) ([]string, string, error) {
	raw := Cfg(name, "src-pool")
	if raw == "" {
		return nil, "", nil
	}
	pool, ok := ValidateSrcPool(strings.Split(raw, ","))
	if !ok {
		return nil, "", fmt.Errorf("invalid source pool for %s", name)
	}
	if len(pool) < 2 {
		return pool, "", nil
	}
	mode := orStr(Cfg(name, "src-pool-mode"), "active-backup")
	if !ValidateSrcPoolMode(mode) {
		return nil, "", fmt.Errorf("invalid source pool mode for %s", name)
	}
	return pool, mode, nil
}

func reversePeerList(ips []string, port string) string {
	peers := make([]string, len(ips))
	for i, ip := range ips {
		peers[i] = JoinHP(ip, port)
	}
	return strings.Join(peers, ",")
}

// editReversePeers retries only a rejected peer-mode. Transport errors may
// mean the edit already ran, and unrelated refusals must reach the caller.
func editReversePeers(name, twin string, set map[string]string, dropMode bool, extraDrop ...string) (legacy bool, err error) {
	params := map[string]any{"name": twin, "set": set}
	var drop []string
	if dropMode {
		drop = append(drop, "peer-mode")
	}
	drop = append(drop, extraDrop...)
	if len(drop) > 0 {
		params["drop"] = drop
	}
	reply, refused, err := ipRolesKharejCall(name, "tunnel.edit", params)
	if err == nil && refused != "" && (dropMode || set["peer-mode"] != "") &&
		(reply["key"] == "peer-mode" || strings.Contains(strings.ToLower(refused), "peer-mode")) {
		legacy = true
		peers := maps.Clone(set)
		delete(peers, "peer-mode")
		retryParams := map[string]any{"name": twin, "set": peers}
		if len(extraDrop) > 0 {
			retryParams["drop"] = extraDrop
		}
		_, refused, err = ipRolesKharejCall(name, "tunnel.edit", retryParams)
	}
	if err != nil {
		return false, err
	}
	if refused != "" {
		return false, fmt.Errorf("%s", refused)
	}
	return legacy, nil
}

const legacyPeerNote = "The exit server accepted the reverse peers without peer-mode."

func rotateIPs(ips []string, offset int) []string {
	n := len(ips)
	if n <= 1 {
		out := make([]string, n)
		copy(out, ips)
		return out
	}
	shift := ((offset % n) + n) % n
	out := make([]string, n)
	for i := range n {
		out[i] = ips[(i+shift)%n]
	}
	return out
}

func srcPoolSpreadEnabled(name string) bool {
	return strings.ToLower(strings.TrimSpace(Cfg(name, "src-pool-spread"))) != "false"
}

type revTarget struct {
	peerKey   string
	listenKey string
}

// SyncReverseSrcPool updates all dial targets in one edit so the exit
// restarts at most once, even when several reverse legs share a pool.
func SyncReverseSrcPool(name string) (string, error) {
	var legs []string
	for leg := range strings.SplitSeq(Cfg(name, "carrier"), "+") {
		if leg = CarrierLegBase(strings.TrimSpace(leg)); leg != "" {
			legs = append(legs, leg)
		}
	}
	var targets []revTarget
	var extraDrop []string
	if IsReverse(name) {
		if len(legs) <= 1 {
			lk := "listen"
			if len(legs) == 1 {
				base := legs[0]
				if base == "icmp" || strings.HasPrefix(base, "gre") || strings.HasPrefix(base, "ipip") {
					return "", nil
				}
				if Cfg(name, "listen-"+base) != "" {
					lk = "listen-" + base
				}
				extraDrop = append(extraDrop, "peer-"+base)
			}
			targets = append(targets, revTarget{peerKey: "peer", listenKey: lk})
		} else {
			for _, leg := range legs {
				if leg == "icmp" || strings.HasPrefix(leg, "gre") || strings.HasPrefix(leg, "ipip") {
					continue
				}
				lk := "listen-" + leg
				if Cfg(name, lk) == "" {
					lk = "listen"
				}
				targets = append(targets, revTarget{peerKey: "peer-" + leg, listenKey: lk})
			}
		}
	} else {
		for _, leg := range legs {
			if strings.HasSuffix(leg, "-rev") {
				targets = append(targets, revTarget{peerKey: "peer-" + leg, listenKey: "listen-" + leg})
			}
		}
	}
	if len(targets) == 0 {
		return "", nil
	}
	twin := ipRolesTwin(name, nil)
	if twin == "" {
		return "", nil
	}
	ips, mode, err := reverseSources(name)
	if err != nil {
		return "", err
	}
	if len(ips) == 0 {
		ip := Cfg(name, "src-ip")
		if ip == "" {
			ip = ipRolesOwnIP()
		}
		if net.ParseIP(ip) == nil {
			return "", fmt.Errorf("no valid entry IP for %s", name)
		}
		ips = []string{ip}
	}
	spread := len(ips) >= 2 && srcPoolSpreadEnabled(name)
	set := map[string]string{}
	for i, tgt := range targets {
		_, port, err := net.SplitHostPort(Cfg(name, tgt.listenKey))
		n, parseErr := strconv.ParseUint(port, 10, 16)
		if err != nil || parseErr != nil || n == 0 {
			return "", fmt.Errorf("invalid %s port for %s", tgt.listenKey, name)
		}
		legIPs := ips
		if spread {
			legIPs = rotateIPs(ips, i)
		}
		set[tgt.peerKey] = reversePeerList(legIPs, port)
	}
	if mode != "" {
		set["peer-mode"] = mode
	}
	legacy, err := editReversePeers(name, twin, set, mode == "", extraDrop...)
	if legacy {
		return legacyPeerNote, nil
	}
	return "", err
}
