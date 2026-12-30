package main

import (
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"sort"
	"strings"
	"sync"
)

// mcpMasker provides session-scoped deterministic privacy masking for the MCP server.
// When enabled (the default), tunnel names map deterministically to tunnel-1, tunnel-2, ...,
// hostnames map to host-1, host-2, ..., IPv4/IPv6 host parts are redacted, and WatTunnel
// tokens / PSKs / secrets are replaced with [REDACTED].
type mcpMasker struct {
	enabled bool

	mu          sync.Mutex
	realToAlias map[string]string
	aliasToReal map[string]string
	nextTunnel  int

	hostToAlias map[string]string
	nextHost    int
}

func newMCPMasker(enabled bool) *mcpMasker {
	return &mcpMasker{
		enabled:     enabled,
		realToAlias: map[string]string{},
		aliasToReal: map[string]string{},
		hostToAlias: map[string]string{},
	}
}

// RegisterTunnels seeds the deterministic tunnel-name mapping in sorted order so
// tunnel-1, tunnel-2, ... stay consistent regardless of which tool runs first.
func (m *mcpMasker) RegisterTunnels(names []string) {
	if !m.enabled || len(names) == 0 {
		return
	}
	sorted := make([]string, len(names))
	copy(sorted, names)
	sort.Strings(sorted)
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, n := range sorted {
		m.maskTunnelLocked(n)
	}
}

// RegisterHost registers a hostname (such as os.Hostname() or a peer domain) so it is
// also redacted whenever it appears in free-text logs or diagnostic reports.
func (m *mcpMasker) RegisterHost(host string) {
	if !m.enabled || host == "" {
		return
	}
	host = strings.TrimSpace(host)
	if host == "" || host == "localhost" {
		return
	}
	if _, isIP := redactIPString(host); isIP {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.maskHostLocked(host)
}

func (m *mcpMasker) maskHostLocked(host string) string {
	if alias, ok := m.hostToAlias[host]; ok {
		return alias
	}
	m.nextHost++
	alias := fmt.Sprintf("host-%d", m.nextHost)
	m.hostToAlias[host] = alias
	return alias
}

func (m *mcpMasker) maskTunnelLocked(real string) string {
	if real == "" {
		return ""
	}
	if alias, ok := m.realToAlias[real]; ok {
		return alias
	}
	m.nextTunnel++
	alias := fmt.Sprintf("tunnel-%d", m.nextTunnel)
	m.realToAlias[real] = alias
	m.aliasToReal[alias] = real
	return alias
}

// MaskTunnel returns the deterministic alias for a tunnel name when masking is enabled.
func (m *mcpMasker) MaskTunnel(real string) string {
	if !m.enabled || real == "" {
		return real
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.maskTunnelLocked(real)
}

// ResolveTunnel maps a masked alias (e.g. "tunnel-1") back to its real tunnel name.
// If the input is not a known alias, it is returned unchanged.
func (m *mcpMasker) ResolveTunnel(input string) string {
	if input == "" {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if real, ok := m.aliasToReal[input]; ok {
		return real
	}
	return input
}

// MaskHost masks a hostname (such as the local OS hostname or a non-IP peer domain).
func (m *mcpMasker) MaskHost(host string) string {
	if !m.enabled || host == "" {
		return host
	}
	if redacted, ok := redactIPString(host); ok {
		return redacted
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.maskHostLocked(host)
}

// MaskAddr masks a single address or comma-separated list of peer addresses (IP, ip:port,
// [ipv6]:port, or domain:port). Ports are preserved because they are operationally useful
// and non-identifying.
func (m *mcpMasker) MaskAddr(raw string) string {
	if !m.enabled || raw == "" {
		return raw
	}
	parts := strings.Split(raw, ",")
	for i, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if redacted, ok := redactIPString(p); ok {
			parts[i] = redacted
			continue
		}
		if h, port, err := net.SplitHostPort(p); err == nil {
			if redacted, ok := redactIPString(h); ok {
				if strings.Contains(redacted, ":") {
					parts[i] = "[" + redacted + "]:" + port
				} else {
					parts[i] = redacted + ":" + port
				}
			} else {
				parts[i] = m.MaskHost(h) + ":" + port
			}
			continue
		}
		parts[i] = m.MaskHost(p)
	}
	return strings.Join(parts, ",")
}

// redactIPString checks if s is a valid IPv4 or IPv6 literal and returns its redacted form.
func redactIPString(s string) (string, bool) {
	trimmed := strings.TrimPrefix(strings.TrimSuffix(s, "]"), "[")
	addr, err := netip.ParseAddr(trimmed)
	if err != nil {
		return "", false
	}
	addr = addr.Unmap()
	if addr.Is4() {
		b := addr.As4()
		return fmt.Sprintf("%d.%d.x.x", b[0], b[1]), true
	}
	b := addr.As16()
	h0 := uint16(b[0])<<8 | uint16(b[1])
	h1 := uint16(b[2])<<8 | uint16(b[3])
	return fmt.Sprintf("%x:%x::xxxx", h0, h1), true
}

var (
	// WatTunnel tokens and pairing strings.
	reWatToken   = regexp.MustCompile(`\bwat1:[A-Za-z0-9+/=_.:-]+\b`)
	reWatPairing = regexp.MustCompile(`\bwatp1:[A-Za-z0-9+/=_.:|-]+\b`)

	// Authorization headers/fields: covers Basic, Bearer, Token, Digest, or bare credential.
	reAuthHeader = regexp.MustCompile(`(?i)\b(authorization\s*[:=]\s*"?(?:(?:bearer|basic|token|digest)\s+)?)[^\s,;"]+`)

	// JSON-quoted secret fields like "psk":"secret", "token": "abc", "key":"...", "password":"...".
	reSecretJSON = regexp.MustCompile(`(?i)("(?:key|psk|secret|token|password|passwd|auth|x-request-id)"\s*:\s*)"[^"]*"`)

	// Unquoted/log key=value or key: value fields.
	reSecretKV = regexp.MustCompile(`(?i)\b(key|psk|secret|token|password|passwd|auth|x-request-id)(\s*[:=]\s*)(?:"[^"]*"|'[^']*'|[^\s,;}]+)`)

	// Candidate IPv4 and IPv6 tokens (validated with netip.ParseAddr before redacting).
	reIPv4 = regexp.MustCompile(`\b(\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3})\b`)
	reIPv6 = regexp.MustCompile(`(?i)(\[[0-9a-f:]+:[0-9a-f:]+\]|\b[0-9a-f]{0,4}:[0-9a-f:]*:[0-9a-f]{0,4}\b)`)
)

// MaskText redacts secrets, known tunnel names, known hostnames, and IPv4/IPv6 addresses
// from freeform text such as journal logs or doctor diagnostic reports.
func (m *mcpMasker) MaskText(s string) string {
	if !m.enabled || s == "" {
		return s
	}

	// 1. Redact WatTunnel tokens and pairing lines.
	s = reWatToken.ReplaceAllString(s, "wat1:[REDACTED]")
	s = reWatPairing.ReplaceAllString(s, "watp1:[REDACTED]")

	// 2. Redact Authorization headers, JSON-quoted secrets, and key=value secrets.
	s = reAuthHeader.ReplaceAllString(s, "${1}[REDACTED]")
	s = reSecretJSON.ReplaceAllString(s, `${1}"[REDACTED]"`)
	s = reSecretKV.ReplaceAllString(s, "${1}${2}[REDACTED]")

	// 3. Replace known real tunnel names and registered hostnames (longest-first).
	m.mu.Lock()
	type pair struct {
		real  string
		alias string
	}
	pairs := make([]pair, 0, len(m.realToAlias)+len(m.hostToAlias))
	for real, alias := range m.realToAlias {
		pairs = append(pairs, pair{real: real, alias: alias})
	}
	for real, alias := range m.hostToAlias {
		pairs = append(pairs, pair{real: real, alias: alias})
	}
	m.mu.Unlock()

	sort.Slice(pairs, func(i, j int) bool {
		if len(pairs[i].real) != len(pairs[j].real) {
			return len(pairs[i].real) > len(pairs[j].real)
		}
		return pairs[i].real < pairs[j].real
	})
	for _, p := range pairs {
		re := regexp.MustCompile(`(?i)(^|[^A-Za-z0-9_.-])` + regexp.QuoteMeta(p.real) + `($|[^A-Za-z0-9_.-])`)
		s = re.ReplaceAllString(s, "${1}"+p.alias+"${2}")
	}

	// 4. Redact valid IPv4 addresses.
	s = reIPv4.ReplaceAllStringFunc(s, func(tok string) string {
		if redacted, ok := redactIPString(tok); ok {
			return redacted
		}
		return tok
	})

	// 5. Redact valid IPv6 addresses (leaving timestamps like 12:34:56 untouched).
	s = reIPv6.ReplaceAllStringFunc(s, func(tok string) string {
		bracketed := strings.HasPrefix(tok, "[") && strings.HasSuffix(tok, "]")
		inner := tok
		if bracketed {
			inner = tok[1 : len(tok)-1]
		}
		if !isLikelyIPv6(inner) {
			return tok
		}
		if redacted, ok := redactIPString(inner); ok {
			if bracketed {
				return "[" + redacted + "]"
			}
			return redacted
		}
		return tok
	})

	return s
}

// isLikelyIPv6 filters out non-IPv6 colon strings (like HH:MM:SS timestamps) before ParseAddr.
func isLikelyIPv6(s string) bool {
	if strings.Count(s, ":") < 2 {
		return false
	}
	// Reject bare HH:MM:SS timestamps (3 colon-separated decimal pairs with no ::).
	if !strings.Contains(s, "::") {
		parts := strings.Split(s, ":")
		if len(parts) < 4 {
			return false
		}
	}
	addr, err := netip.ParseAddr(s)
	return err == nil && addr.Is6()
}
