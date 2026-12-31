package panel

import (
	"fmt"
	"maps"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/JohnWatsoon/WatTunnel/internal/sysutil"
)

func normalizeRoles(raw map[string]string) (map[string]string, bool) {
	roles := map[string]string{}
	for k, v := range raw {
		ip := net.ParseIP(k)
		if ip == nil || (v != "user" && v != "tunnel" && v != "both") {
			return nil, false
		}
		if _, exists := roles[ip.String()]; exists {
			return nil, false
		}
		roles[ip.String()] = v
	}
	maps.DeleteFunc(roles, func(_, v string) bool { return v == "both" })
	return roles, true
}

func formatRoles(roles map[string]string) string {
	var pairs []string
	for ip, r := range roles {
		if r != "both" {
			pairs = append(pairs, ip+"="+r)
		}
	}
	sort.Strings(pairs)
	return strings.Join(pairs, ",")
}

func (s *Server) ipRoles() map[string]string {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	roles := map[string]string{}
	maps.Copy(roles, s.cfg.IPRoles)
	return roles
}

func (s *Server) apiIPRoles(c *call) {
	c.ok(map[string]any{"ips": s.be.LocalIPs(), "roles": s.ipRoles()})
}

func (s *Server) apiIPRolesSet(c *call) {
	var in struct{ Roles map[string]string }
	if c.json(&in) != nil || in.Roles == nil {
		c.fail(http.StatusBadRequest, "roles required")
		return
	}
	roles, ok := normalizeRoles(in.Roles)
	if !ok {
		c.fail(http.StatusBadRequest, "invalid IP address or role")
		return
	}
	s.cfgMu.Lock()
	next := *s.cfg
	next.IPRoles = roles
	err := next.Save()
	if err == nil {
		s.cfg.IPRoles = roles
		s.ovSeq.Add(1)
	}
	s.cfgMu.Unlock()
	s.audit(c, "ip-roles", formatRoles(roles), errText(err))
	if err != nil {
		c.fail(http.StatusInternalServerError, err.Error())
		return
	}
	c.ok(map[string]any{"ok": true, "roles": roles})
}

func (s *Server) defaultBind() string {
	roles := s.ipRoles()
	for _, role := range roles {
		if role == "tunnel" {
			var users []string
			for _, nic := range s.be.LocalIPs() {
				if roles[nic.IP] != "tunnel" {
					users = append(users, nic.IP)
				}
			}
			return strings.Join(users, ",")
		}
	}
	return ""
}

// TunnelIPConfig is shared with the manager, which imports panel.
type TunnelIPConfig struct {
	Bind          string   `json:"bind"`
	SrcPool       []string `json:"src_pool"`
	SrcPoolMode   string   `json:"src_pool_mode"`
	SrcPoolSpread string   `json:"src_pool_spread"`
	PeerIP        string   `json:"peer_ip,omitempty"`
	PeerPool      []string `json:"peer_pool"`
	PeerPoolMode  string   `json:"peer_pool_mode"`
	PeerV4        string   `json:"peer_v4"`
	PeerV6        string   `json:"peer_v6"`
	// Reverse entry tunnels listen locally, so the normal dialer options
	// may not expose src-ip. nil preserves the current single address.
	ReverseSrcIP *string `json:"-"`
}

func NormalizePool(ips []string) ([]string, bool) {
	out := []string{}
	seen := map[string]bool{}
	for _, s := range ips {
		ip := net.ParseIP(strings.TrimSpace(s))
		if ip == nil {
			return nil, false
		}
		if !seen[ip.String()] {
			seen[ip.String()] = true
			out = append(out, ip.String())
		}
	}
	return out, true
}

func NormalizeBind(s string) (string, bool) {
	if strings.TrimSpace(s) == "" {
		return "", true
	}
	ips, ok := NormalizePool(strings.Split(s, ","))
	return strings.Join(ips, ","), ok
}

func ValidPoolMode(m string) bool {
	return m == "" || m == "active-backup" || m == "adaptive" || m == "balanced"
}

func NormalizePeerPool(ips []string) ([]string, bool) {
	out := []string{}
	seen := map[string]bool{}
	for _, raw := range ips {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		host, port, err := net.SplitHostPort(s)
		if err != nil {
			host, port = s, ""
			if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
				host = s[1 : len(s)-1]
			}
		} else if n, perr := strconv.ParseUint(port, 10, 16); perr != nil || n == 0 {
			return nil, false
		}
		ip := net.ParseIP(host)
		if ip == nil {
			return nil, false
		}
		norm := ip.String()
		if port != "" {
			norm = net.JoinHostPort(norm, strings.TrimLeft(port, "0"))
		}
		if !seen[norm] {
			seen[norm] = true
			out = append(out, norm)
		}
	}
	return out, true
}

func (v *TunnelIPConfig) Normalize() error {
	var ok bool
	if v.Bind, ok = NormalizeBind(v.Bind); !ok {
		return fmt.Errorf("invalid bind list")
	}
	if v.SrcPool, ok = NormalizePool(v.SrcPool); !ok {
		return fmt.Errorf("invalid source pool")
	}
	if !ValidPoolMode(v.SrcPoolMode) {
		return fmt.Errorf("invalid source pool mode")
	}
	if v.PeerIP != "" {
		ip, valid := sysutil.NormalizeSrcIP(v.PeerIP)
		if !valid {
			return fmt.Errorf("invalid peer IP")
		}
		v.PeerIP = ip
	}
	if v.PeerPool, ok = NormalizePeerPool(v.PeerPool); !ok {
		return fmt.Errorf("invalid peer pool")
	}
	if !ValidPoolMode(v.PeerPoolMode) {
		return fmt.Errorf("invalid peer pool mode")
	}
	switch strings.ToLower(strings.TrimSpace(v.SrcPoolSpread)) {
	case "", "true":
		v.SrcPoolSpread = ""
	case "false":
		v.SrcPoolSpread = "false"
	default:
		return fmt.Errorf("invalid source pool spread")
	}
	if v.ReverseSrcIP != nil {
		ip, valid := sysutil.NormalizeSrcIP(*v.ReverseSrcIP)
		if !valid {
			return fmt.Errorf("invalid reverse source IP")
		}
		v.ReverseSrcIP = &ip
	}
	for i, p := range []*string{&v.PeerV4, &v.PeerV6} {
		if *p == "" {
			continue
		}
		host, port, err := net.SplitHostPort(*p)
		if err != nil {
			host, port = *p, ""
		} else {
			n, e := strconv.ParseUint(port, 10, 16)
			if e != nil || n == 0 {
				return fmt.Errorf("invalid peer port")
			}
		}
		ip := net.ParseIP(host)
		if ip != nil {
			if (ip.To4() != nil) != (i == 0) {
				return fmt.Errorf("invalid peer address family")
			}
			host = ip.String()
		} else if port == "" || !domainRe.MatchString(strings.ToLower(host)) {
			return fmt.Errorf("invalid peer host")
		}
		*p = host
		if port != "" {
			*p = net.JoinHostPort(host, port)
		}
	}
	return nil
}

var readTunnelIPs func(string) TunnelIPConfig
var saveTunnelIPs func(string, TunnelIPConfig) error

// RegisterTunnelIPConfig connects the manager without an import cycle.
func RegisterTunnelIPConfig(read func(string) TunnelIPConfig, save func(string, TunnelIPConfig) error) {
	readTunnelIPs, saveTunnelIPs = read, save
}

func currentTunnelIPs(name string) TunnelIPConfig {
	if readTunnelIPs != nil {
		return readTunnelIPs(name)
	}
	return TunnelIPConfig{SrcPool: []string{}, PeerPool: []string{}}
}

func (v TunnelIPConfig) empty() bool {
	return v.Bind == "" && len(v.SrcPool) == 0 && v.SrcPoolMode == "" && v.SrcPoolSpread == "" && v.PeerIP == "" && len(v.PeerPool) == 0 && v.PeerPoolMode == "" && v.PeerV4 == "" && v.PeerV6 == ""
}

func (v TunnelIPConfig) apply(name string) error {
	if saveTunnelIPs == nil || !nameRe.MatchString(name) {
		return fmt.Errorf("cannot apply tunnel IP settings to %q", name)
	}
	return saveTunnelIPs(name, v)
}
