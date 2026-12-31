package main

import (
	"context"
	"fmt"
	"log"
	"math"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JohnWatsoon/WatTunnel/cmd/wattun/panel"
)

// The config file is a tiny YAML subset: `key: value` lines (keys are the flag names), `#` comments, values
// optionally in "double" or 'single' quotes, and one list
//
//	ports:
//	  - 10001
//	  - 10001/udp
//	  - 8443:443       (client listens on 8443, forwards to server port 443; also 5353:53/udp)
//
// A plain N means listen N -> target N. The server's allowlist is the TARGET ports; the client opens the LISTEN ports.
//
// A second list `limits:` holds `- PORT rate=5MB quota=100GB [period=month]` items (see ports.go). The lists are hot-reloaded (see cfgWatcher); every other key needs a restart.

type portSpec struct {
	Port   int // public (client listen) port
	Target int // server port it forwards to (== Port for a plain `N` item)
	UDP    bool
}

// portMap is one client listener: public port Listen forwards to server port Target.
type portMap struct{ Listen, Target int }

type kv struct{ Key, Val string }

type fileConfig struct {
	KVs      []kv // in file order; repeated keys are kept (only "header" may repeat)
	Ports    []portSpec
	PortsSet bool        // a `ports:` key was present (an empty list then means "no ports")
	Limits   []limitSpec // `limits:` list: per-port rate / quota (hot-reloaded)
}

// tcpPorts / udpPorts are the server-side (target) ports, i.e. the allowlist.
func (c *fileConfig) tcpPorts() []int { return c.targets(false) }
func (c *fileConfig) udpPorts() []int { return c.targets(true) }

func (c *fileConfig) targets(udp bool) []int {
	var out []int
	for _, p := range c.Ports {
		if p.UDP == udp {
			out = append(out, p.Target)
		}
	}
	return out
}

// tcpMaps / udpMaps are the client-side listen->target mappings.
func (c *fileConfig) tcpMaps() []portMap { return c.maps(false) }
func (c *fileConfig) udpMaps() []portMap { return c.maps(true) }

func (c *fileConfig) maps(udp bool) []portMap {
	var out []portMap
	for _, p := range c.Ports {
		if p.UDP == udp {
			out = append(out, portMap{p.Port, p.Target})
		}
	}
	return out
}

// plainMaps maps each port to itself.
func plainMaps(ports []int) []portMap {
	out := make([]portMap, len(ports))
	for i, p := range ports {
		out[i] = portMap{p, p}
	}
	return out
}

func (c *fileConfig) get(key string) (string, bool) {
	for i := len(c.KVs) - 1; i >= 0; i-- {
		if c.KVs[i].Key == key {
			return c.KVs[i].Val, true
		}
	}
	return "", false
}

// parseConfig parses txt; known (if non-nil) says which keys exist - anything else is an error.
func parseConfig(txt string, known func(string) bool) (*fileConfig, error) {
	txt = strings.TrimPrefix(txt, "\xef\xbb\xbf") // a BOM (Notepad, PowerShell) must not corrupt the first key
	cfg := &fileConfig{}
	seen := map[string]bool{}
	limitsSeen := false
	list := "" // which list the indented "- item" lines belong to: "ports", "limits" or ""
	for n, line := range strings.Split(txt, "\n") {
		ln := n + 1
		raw := strings.TrimRight(line, "\r")
		t := strings.TrimSpace(stripComment(raw))
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "- ") || t == "-" {
			item := unquote(strings.TrimSpace(t[1:]))
			switch list {
			case "ports":
				specs, err := parsePortItem(item)
				if err != nil {
					return nil, fmt.Errorf("line %d: %v", ln, err)
				}
				for _, ps := range specs {
					for _, o := range cfg.Ports {
						if o.Port == ps.Port && o.UDP == ps.UDP {
							proto := "tcp"
							if ps.UDP {
								proto = "udp"
							}
							return nil, fmt.Errorf("line %d: duplicate listen port %d/%s", ln, ps.Port, proto)
						}
					}
					cfg.Ports = append(cfg.Ports, ps)
				}
			case "limits":
				ls, err := parseLimitItem(item)
				if err != nil {
					return nil, fmt.Errorf("line %d: %v", ln, err)
				}
				cfg.Limits = append(cfg.Limits, ls)
			default:
				return nil, fmt.Errorf("line %d: list item outside of ports: / limits:", ln)
			}
			continue
		}
		if raw[0] == ' ' || raw[0] == '\t' {
			if list == "" {
				return nil, fmt.Errorf("line %d: unexpected indentation", ln)
			}
			if !strings.HasPrefix(t, "- ") && t != "-" { // inside a list only list items may be indented
				return nil, fmt.Errorf("line %d: indented line inside %s: is not a '- item'", ln, list)
			}
		}
		list = ""
		k, v, ok := strings.Cut(t, ":")
		k = strings.TrimSpace(k)
		if !ok || k == "" {
			return nil, fmt.Errorf("line %d: want 'key: value'", ln)
		}
		v = unquote(strings.TrimSpace(v))
		if k == "ports" {
			if v != "" {
				return nil, fmt.Errorf("line %d: ports: takes a list of '- PORT' lines", ln)
			}
			if cfg.PortsSet {
				return nil, fmt.Errorf("line %d: duplicate key ports", ln)
			}
			cfg.PortsSet, list = true, "ports"
			continue
		}
		if k == "limits" {
			if v != "" {
				return nil, fmt.Errorf("line %d: limits: takes a list of '- PORT rate=... quota=... [period=day|week|month]' lines", ln)
			}
			if limitsSeen {
				return nil, fmt.Errorf("line %d: duplicate key limits", ln)
			}
			limitsSeen, list = true, "limits"
			continue
		}
		if known != nil && !known(k) {
			return nil, fmt.Errorf("line %d: unknown key %q", ln, k)
		}
		if seen[k] && k != "header" {
			return nil, fmt.Errorf("line %d: duplicate key %q", ln, k)
		}
		seen[k] = true
		cfg.KVs = append(cfg.KVs, kv{k, v})
	}
	return cfg, nil
}

// stripComment removes a trailing `# ...` that is outside quotes and starts a line or follows whitespace.
func stripComment(s string) string {
	var q byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case q != 0:
			if c == q {
				q = 0
			}
		case c == '"' || c == '\'':
			q = c
		case c == '#' && (i == 0 || s[i-1] == ' ' || s[i-1] == '\t'):
			return s[:i]
		}
	}
	return s
}

func unquote(v string) string {
	if len(v) >= 2 && (v[0] == '"' || v[0] == '\'') && v[len(v)-1] == v[0] {
		return v[1 : len(v)-1]
	}
	return v
}

// splitPortProto separates an optional case-insensitive /tcp, /udp, or /both (also /tcp+udp, /udp+tcp, /tcpudp,
// /udptcp) suffix from a port or range item. No suffix defaults to TCP.
func splitPortProto(s string) (base string, tcp, udp bool) {
	s = strings.TrimSpace(s)
	i := strings.LastIndexByte(s, '/')
	if i >= 0 {
		switch strings.ToLower(strings.TrimSpace(s[i+1:])) {
		case "udp":
			return strings.TrimSpace(s[:i]), false, true
		case "tcp":
			return strings.TrimSpace(s[:i]), true, false
		case "both", "tcp+udp", "udp+tcp", "tcpudp", "udptcp":
			return strings.TrimSpace(s[:i]), true, true
		}
	}
	return s, true, false
}

func parsePortItem(s string) ([]portSpec, error) {
	s, wantTCP, wantUDP := splitPortProto(s)
	l, t, mapped := strings.Cut(s, ":")
	port := func(x string) (int, error) {
		n, err := strconv.Atoi(strings.TrimSpace(x))
		if err != nil || n < 1 || n > 65535 {
			return 0, fmt.Errorf("bad port %q", x)
		}
		return n, nil
	}
	parseRange := func(x string) (int, int, error) {
		x = strings.TrimSpace(x)
		if strings.Contains(x, "-") {
			s1, s2, _ := strings.Cut(x, "-")
			p1, err1 := port(s1)
			p2, err2 := port(s2)
			if err1 != nil || err2 != nil || p1 > p2 {
				return 0, 0, fmt.Errorf("bad port range %q", x)
			}
			return p1, p2, nil
		}
		p, err := port(x)
		return p, p, err
	}
	lStart, lEnd, err := parseRange(l)
	if err != nil {
		return nil, err
	}
	countL := lEnd - lStart + 1
	var tStart, tEnd int
	if mapped {
		tStart, tEnd, err = parseRange(t)
		if err != nil {
			return nil, err
		}
		countT := tEnd - tStart + 1
		if countL != countT {
			return nil, fmt.Errorf("port range lengths must match: %q (%d ports) vs %q (%d ports)", l, countL, t, countT)
		}
	} else {
		tStart = lStart
	}
	mult := 1
	if wantTCP && wantUDP {
		mult = 2
	}
	out := make([]portSpec, 0, countL*mult)
	for i := 0; i < countL; i++ {
		if wantTCP {
			out = append(out, portSpec{Port: lStart + i, Target: tStart + i, UDP: false})
		}
		if wantUDP {
			out = append(out, portSpec{Port: lStart + i, Target: tStart + i, UDP: true})
		}
	}
	return out, nil
}

// cfgWatcher polls the config file like -allow-file: a changed ports list is handed to onPorts, any other changed
// key is reported as "restart needed". A file that fails to parse keeps the previous state.
type cfgWatcher struct {
	path     string
	known    func(string) bool
	skip     func(key string) bool // keys overridden on the command line: the file value is not in effect
	onPorts  func(*fileConfig) []error
	onLimits func(*fileConfig) // optional
	onMaxMB  func(float64)     // optional: hot-reload max-mbps (0 = removed / carrier default)
	interval time.Duration
	logf     func(string, ...any) // nil: log.Printf

	mu     sync.Mutex
	mtime  time.Time
	size   int64
	base   map[string]string // effective non-port values (key -> joined values) at startup
	ports  string
	limits string
	retry  bool // the last onPorts failed to open a port: re-apply on every tick until it succeeds
}

func flatten(c *fileConfig) map[string]string {
	m := map[string]string{}
	for _, e := range c.KVs {
		if old, ok := m[e.Key]; ok {
			m[e.Key] = old + "\x00" + e.Val
		} else {
			m[e.Key] = e.Val
		}
	}
	return m
}

func portsKey(c *fileConfig) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%v", c.PortsSet)
	for _, p := range c.Ports {
		fmt.Fprintf(&b, ",%d:%d/%v", p.Port, p.Target, p.UDP)
	}
	return b.String()
}

// start records the startup config as the baseline (the file was already parsed and applied by the caller).
func (w *cfgWatcher) start(initial *fileConfig) {
	w.base, w.ports, w.limits = flatten(initial), portsKey(initial), limitsKey(initial)
	if st, err := os.Stat(w.path); err == nil {
		w.mtime, w.size = st.ModTime(), st.Size()
	}
}

func (w *cfgWatcher) run() {
	w.runCtx(context.Background())
}

func (w *cfgWatcher) runCtx(ctx context.Context) {
	tk := time.NewTicker(w.interval)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			w.check()
		}
	}
}

// check performs one poll.
func (w *cfgWatcher) check() {
	w.mu.Lock()
	defer w.mu.Unlock()
	logf := w.logf
	if logf == nil {
		logf = log.Printf
	}
	st, err := os.Stat(w.path)
	if err != nil {
		return
	}
	changed := !st.ModTime().Equal(w.mtime) || st.Size() != w.size
	if !changed && !w.retry { // a pending listen retry re-reads the unchanged file
		return
	}
	b, err := os.ReadFile(w.path)
	if err != nil {
		return
	}
	cfg, err := parseConfig(string(b), w.known)
	w.mtime, w.size = st.ModTime(), st.Size() // a broken file is not re-parsed (and re-logged) until it changes again
	if err != nil {
		if changed { // a retry tick must not re-log the same broken file
			logf("config %s: %v (keeping the previous config)", w.path, err)
		}
		return
	}
	now := flatten(cfg)
	maxChanged := false
	for k, v := range now {
		if old, ok := w.base[k]; (!ok || old != v) && (w.skip == nil || !w.skip(k)) {
			if k == "max-mbps" && w.onMaxMB != nil {
				maxChanged = true
				continue
			}
			logf("config: restart needed for %s", k)
			w.base[k] = v
		}
	}
	for k := range w.base {
		if _, ok := now[k]; !ok && (w.skip == nil || !w.skip(k)) {
			if k == "max-mbps" && w.onMaxMB != nil {
				maxChanged = true
				continue
			}
			logf("config: restart needed for %s (removed)", k)
			delete(w.base, k)
		}
	}
	if maxChanged {
		var mb float64
		valid := true
		if raw := strings.TrimSpace(now["max-mbps"]); raw != "" {
			v, err := strconv.ParseFloat(raw, 64)
			if err != nil || v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
				logf("config %s: bad max-mbps %q (keeping previous)", w.path, raw)
				valid = false
			} else {
				mb = v
			}
		}
		if valid {
			if raw, ok := now["max-mbps"]; ok {
				w.base["max-mbps"] = raw
			} else {
				delete(w.base, "max-mbps")
			}
			w.onMaxMB(mb)
		}
	}
	if pk := portsKey(cfg); pk != w.ports || w.retry {
		w.ports = pk
		errs := w.onPorts(cfg)
		w.retry = len(errs) > 0 // retry a failed listen on every tick, not only on the next edit (audit 2026-10-22)
	}
	if lk := limitsKey(cfg); lk != w.limits {
		w.limits = lk
		if w.onLimits != nil {
			w.onLimits(cfg)
		}
	}
}

func parseBindList(value string) []string {
	var hosts []string
	seen := map[string]bool{}
	for _, part := range strings.Split(value, ",") {
		host := strings.TrimSpace(part)
		if strings.HasSuffix(host, "]:") {
			host = strings.TrimSuffix(host, ":")
		}
		host = strings.Trim(host, "[]")
		if ip := net.ParseIP(host); ip != nil {
			host = ip.String()
		}
		if host != "" && !seen[host] {
			hosts = append(hosts, host)
			seen[host] = true
		}
	}
	if len(hosts) == 0 {
		return []string{"0.0.0.0"}
	}
	return hosts
}

func parseSrcPool(value string) ([]string, error) {
	if strings.TrimSpace(value) == "" {
		return nil, nil
	}
	var sources []string
	seen := map[string]bool{}
	for _, part := range strings.Split(value, ",") {
		ip := net.ParseIP(strings.Trim(strings.TrimSpace(part), "[]"))
		if ip == nil {
			return nil, fmt.Errorf("invalid -src-pool IP %q", part)
		}
		if !seen[ip.String()] {
			sources = append(sources, ip.String())
			seen[ip.String()] = true
		}
	}
	return sources, nil
}

type sourceRoute struct{ src, peer string }

func sourceRoutes(sources []string, fallback, v4, v6 string, udp bool) []sourceRoute {
	var fallbackPort string
	for _, ep := range strings.Split(fallback, ",") {
		if _, p, err := net.SplitHostPort(strings.TrimSpace(ep)); err == nil && p != "" {
			fallbackPort = p
			break
		}
	}
	withPort := func(ep string) string {
		ep = strings.TrimSpace(ep)
		if ep == "" {
			return ""
		}
		if _, _, err := net.SplitHostPort(ep); err == nil {
			return ep
		}
		if fallbackPort != "" {
			bare := strings.Trim(ep, "[]")
			if ip := net.ParseIP(bare); ip != nil {
				return net.JoinHostPort(ip.String(), fallbackPort)
			}
			if !strings.Contains(ep, ":") {
				return net.JoinHostPort(ep, fallbackPort)
			}
		}
		return ep
	}
	v4, v6 = withPort(v4), withPort(v6)
	var routes []sourceRoute
	for _, src := range sources {
		is4 := net.ParseIP(src).To4() != nil
		preferred, network := v6, "ip6"
		if is4 {
			preferred, network = v4, "ip4"
		}
		for _, endpoint := range append([]string{preferred}, strings.Split(fallback, ",")...) {
			endpoint = strings.TrimSpace(endpoint)
			host, port, err := net.SplitHostPort(endpoint)
			if err != nil || host == "" || port == "" {
				continue
			}
			if ip := net.ParseIP(host); ip != nil {
				if (ip.To4() != nil) != is4 {
					continue
				}
			} else {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				ips, err := net.DefaultResolver.LookupIP(ctx, network, host)
				cancel()
				if err != nil || len(ips) == 0 {
					continue
				}
				// UDP resolves without a family hint. TCP uses the local address
				// to select its family and needs the hostname for TLS.
				if udp {
					endpoint = net.JoinHostPort(ips[0].String(), port)
				}
			}
			routes = append(routes, sourceRoute{src, endpoint})
			break
		}
	}
	return routes
}

func validateSrcPoolMode(mode string) error {
	switch mode {
	case "active-backup", "adaptive", "balanced":
		return nil
	}
	return fmt.Errorf("invalid -src-pool-mode %q (want active-backup, adaptive or balanced)", mode)
}

// effectivePeerMode applies the server default after YAML and CLI flags have
// been merged. An explicit balanced setting overrides an ordered source pool.
func effectivePeerMode(mode, srcPoolMode string, server bool) (string, error) {
	if mode == "" && server {
		mode = srcPoolMode
	}
	if mode != "" && validateSrcPoolMode(mode) != nil {
		return "", fmt.Errorf("invalid -peer-mode %q (want active-backup, adaptive or balanced)", mode)
	}
	return mode, nil
}

// bondSourceRoutes plans direct children once so sizing and construction use
// the same DNS results. Reverse listeners and kernel tunnels stay singletons.
func bondSourceRoutes(bases, sources []string, server, reverse bool, peerFor func(string) string, v4, v6 string) map[string][]sourceRoute {
	return bondDirectRoutes(bases, sources, nil, "", server, reverse, peerFor, v4, v6)
}

func parsePeerPool(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	out, ok := panel.NormalizePeerPool(strings.Split(raw, ","))
	if !ok {
		return nil, fmt.Errorf("invalid -peer-pool IP or port")
	}
	return out, nil
}

func peerRoutes(sources []string, singleSrc string, peers []string, fallback, v4, v6 string, udp bool) []sourceRoute {
	if len(peers) < 2 {
		if len(sources) < 2 {
			return nil
		}
		return sourceRoutes(sources, fallback, v4, v6, udp)
	}
	var fallbackPort string
	for _, ep := range strings.Split(fallback, ",") {
		if _, p, err := net.SplitHostPort(strings.TrimSpace(ep)); err == nil && p != "" {
			fallbackPort = p
			break
		}
	}
	withPort := func(ep string) string {
		ep = strings.TrimSpace(ep)
		if ep == "" {
			return ""
		}
		if _, _, err := net.SplitHostPort(ep); err == nil {
			return ep
		}
		if fallbackPort != "" {
			bare := strings.Trim(ep, "[]")
			if ip := net.ParseIP(bare); ip != nil {
				return net.JoinHostPort(ip.String(), fallbackPort)
			}
		}
		return ep
	}
	peerIs4 := func(ep string) (bool, bool) {
		h, p, err := net.SplitHostPort(ep)
		if err != nil || h == "" || p == "" {
			return false, false
		}
		ip := net.ParseIP(h)
		if ip == nil {
			return false, false
		}
		return ip.To4() != nil, true
	}

	var resolved []string
	seen := make(map[string]bool)
	for _, raw := range peers {
		ep := withPort(raw)
		if _, ok := peerIs4(ep); ok && !seen[ep] {
			seen[ep] = true
			resolved = append(resolved, ep)
		}
	}
	if len(resolved) == 0 {
		return nil
	}

	if len(sources) < 2 {
		src := singleSrc
		if len(sources) == 1 {
			src = sources[0]
		}
		srcIP := net.ParseIP(strings.Trim(strings.TrimSpace(src), "[]"))
		var routes []sourceRoute
		for _, ep := range resolved {
			is4, _ := peerIs4(ep)
			useSrc := ""
			if srcIP != nil && (srcIP.To4() != nil) == is4 {
				useSrc = srcIP.String()
			}
			routes = append(routes, sourceRoute{src: useSrc, peer: ep})
		}
		return routes
	}

	// Both src-pool and peer-pool active: pair by IP family so every chosen
	// Exit IP and Iran source IP of a matching family gets a leg.
	var src4, src6 []string
	for _, s := range sources {
		if ip := net.ParseIP(s); ip != nil {
			if ip.To4() != nil {
				src4 = append(src4, ip.String())
			} else {
				src6 = append(src6, ip.String())
			}
		}
	}
	var routes []sourceRoute
	used4, used6 := 0, 0
	firstP4, firstP6 := "", ""
	for _, ep := range resolved {
		is4, _ := peerIs4(ep)
		if is4 {
			if len(src4) == 0 {
				continue
			}
			if firstP4 == "" {
				firstP4 = ep
			}
			routes = append(routes, sourceRoute{src: src4[used4%len(src4)], peer: ep})
			used4++
		} else {
			if len(src6) == 0 {
				continue
			}
			if firstP6 == "" {
				firstP6 = ep
			}
			routes = append(routes, sourceRoute{src: src6[used6%len(src6)], peer: ep})
			used6++
		}
	}
	for i := used4; i < len(src4) && firstP4 != ""; i++ {
		routes = append(routes, sourceRoute{src: src4[i], peer: firstP4})
	}
	for i := used6; i < len(src6) && firstP6 != ""; i++ {
		routes = append(routes, sourceRoute{src: src6[i], peer: firstP6})
	}
	return routes
}

func bondDirectRoutes(bases, sources, peers []string, singleSrc string, server, reverse bool, peerFor func(string) string, v4, v6 string) map[string][]sourceRoute {
	if server || reverse || (len(sources) < 2 && len(peers) < 2) {
		return nil
	}
	routes := make(map[string][]sourceRoute)
	for _, leg := range bases {
		if strings.HasSuffix(leg, "-rev") || kernTunCarrier[leg] {
			continue
		}
		if len(bases) == 1 && leg != "udp" && !poolCarriers[leg] {
			continue
		}
		if r := peerRoutes(sources, singleSrc, peers, peerFor(leg), v4, v6, leg == "udp"); len(r) > 0 {
			routes[leg] = r
		}
	}
	return routes
}
