package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JohnWatsoon/WatTunnel/cmd/wattun/mgr"
	"github.com/JohnWatsoon/WatTunnel/cmd/wattun/panel"
)

var (
	mcpListPeers     = panel.MCPListPeers
	mcpPeerRPC       = panel.MCPRPC
	mcpPanelDataDir  = func() string { return filepath.Join("/var/lib", mgr.P.Prefix, "panel") }
	mcpPanelConfPath = func() string { return filepath.Join(mgr.P.Conf, "panel.conf") }
	mcpReadCfg       = mgr.Cfg
	mcpReadActiveIP  = mgr.ActiveLocalIP
	mcpReadMetrics   = activeMetricsAddrs
)

func mcpReadV2ToolDefs() []mcpToolDef {
	def := func(name, desc string, props map[string]any, required ...string) mcpToolDef {
		schema := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
		if len(required) > 0 {
			schema["required"] = required
		}
		return mcpToolDef{Name: name, Description: desc, InputSchema: schema, Annotations: readOnlyAnn()}
	}
	tunnel := map[string]any{"type": "string", "minLength": 1}
	entry := map[string]any{"type": "string", "description": "Peer Entry ID or label. Omit for Primary."}
	return []mcpToolDef{
		def("fleet", "Entry availability, host roles, versions, tunnel counts and shared Exits.", map[string]any{}),
		def("traffic", "Daily bytes, hourly totals (last 48 hours), and tunnel bytes. Use entry 'all' for fleet totals. Peer hourly totals are unavailable with a tunnel filter.", map[string]any{"entry": entry, "tunnel": tunnel, "days": map[string]any{"type": "integer", "minimum": 1, "maximum": 90, "default": 7}}),
		def("ports", "Live per-port connections, rates, bytes, speed limits and quotas.", map[string]any{"entry": entry, "tunnel": tunnel}, "tunnel"),
	}
}

func (s *mcpServer) enrichStatusPayload(base map[string]any, tunnels []panel.Tunnel) map[string]any {
	roles := map[string]string{}
	if c, err := panel.LoadConfig(mcpPanelConfPath()); err == nil {
		for _, ip := range slices.Sorted(maps.Keys(c.IPRoles)) {
			key := s.mask.MaskAddr(ip)
			if _, exists := roles[key]; exists {
				key += fmt.Sprintf("#%d", len(roles)+1)
			}
			roles[key] = c.IPRoles[ip]
		}
	}
	if h, ok := base["host"].(map[string]any); ok {
		h["ip_roles"] = roles
	}
	// Status uses a function-local output struct. Preserve its JSON tags and omissions.
	raw, err := json.Marshal(base["tunnels"])
	var rows []map[string]any
	if err != nil || json.Unmarshal(raw, &rows) != nil || len(rows) != len(tunnels) {
		return base
	}
	for i, t := range tunnels {
		r := rows[i]
		r["name"] = s.mask.MaskTunnel(t.Name)
		r["bind"] = s.mask.MaskAddr(mcpReadCfg(t.Name, "bind"))
		pool := []string{}
		for _, ip := range strings.Split(mcpReadCfg(t.Name, "src-pool"), ",") {
			if ip = strings.TrimSpace(ip); ip != "" {
				pool = append(pool, s.mask.MaskAddr(ip))
			}
		}
		r["src_pool"] = pool
		r["src_pool_mode"] = mcpReadCfg(t.Name, "src-pool-mode")
		r["src_pool_spread"] = mcpReadCfg(t.Name, "src-pool-spread") != "false"
		r["active_local_ip"] = s.mask.MaskAddr(mcpReadActiveIP(t.Name))
	}
	base["tunnels"] = rows
	return base
}

func (s *mcpServer) enrichPathStats(name string, paths []mgr.PathInfo) (string, []map[string]any) {
	out := make([]map[string]any, 0, len(paths))
	for _, p := range paths {
		out = append(out, map[string]any{"name": s.mask.MaskText(p.Name), "rtt": p.RTT, "loss": p.Loss, "share": p.Share, "alive": p.Alive, "muted": p.Muted, "src_ip": s.mask.MaskAddr(p.SrcIP)})
	}
	return s.mask.MaskAddr(mcpReadActiveIP(name)), out
}

func mcpReadPeer(ctx context.Context, q, path string) (json.RawMessage, panel.MCPPeerEntry, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	status, raw, p, err := mcpPeerRPC(ctx, mcpPanelDataDir(), q, http.MethodGet, path, nil)
	if err != nil {
		if ctx.Err() != nil {
			return nil, p, ctx.Err()
		}
		return nil, p, errors.New("entry unavailable")
	}
	if status < 200 || status >= 300 {
		return nil, p, fmt.Errorf("entry returned HTTP %d", status)
	}
	return raw, p, nil
}

var mcpReadDNS = regexp.MustCompile(`(?i)\b(?:[a-z0-9_-]+\.)+[a-z][a-z0-9-]*\b`)

func (s *mcpServer) redactRead(key string, v any) any {
	switch x := v.(type) {
	case string:
		switch key {
		case "host", "hostname", "peer", "label", "ip", "ip6", "ips", "bind", "src_ip", "active_local_ip", "src_pool", "peer_pool", "peer_ip":
			return s.mask.MaskAddr(x)
		case "name", "tunnel", "via":
			return s.mask.MaskTunnel(x)
		}
		return mcpReadDNS.ReplaceAllStringFunc(s.mask.MaskText(x), s.mask.MaskHost)
	case []string:
		out := make([]string, len(x))
		for i, a := range x {
			out[i] = s.redactRead(key, a).(string)
		}
		return out
	case []any:
		for i, a := range x {
			x[i] = s.redactRead(key, a)
		}
	case map[string]any:
		out := map[string]any{}
		for k, a := range x {
			field := k
			switch key {
			case "totals", "tunnels", "twins", "blocked":
				field = s.mask.MaskTunnel(k)
			case "ip_roles", "geo":
				field = s.mask.MaskAddr(k)
			default:
				field = mcpReadDNS.ReplaceAllStringFunc(s.mask.MaskText(k), s.mask.MaskHost)
			}
			out[field] = s.redactRead(k, a)
		}
		return out
	}
	return v
}

func (s *mcpServer) readEntry(p panel.MCPPeerEntry) map[string]any {
	label := p.Label
	if p.ID != "" {
		label = s.mask.MaskAddr(label)
	}
	return map[string]any{"id": p.ID, "label": label}
}

func (s *mcpServer) forwardReadToEntry(ctx context.Context, q, path string) (any, error) {
	raw, p, err := mcpReadPeer(ctx, q, path)
	if err != nil {
		return nil, err
	}
	var v any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if !json.Valid(raw) || dec.Decode(&v) != nil {
		return nil, errors.New("invalid entry response")
	}
	if s.mask.enabled {
		v = s.redactRead("", v)
	}
	out, ok := v.(map[string]any)
	if !ok {
		out = map[string]any{"data": v}
	}
	out["entry"] = s.readEntry(p)
	return out, nil
}

// Preserve pairing order while fetching independent snapshots concurrently.
func mcpReadAll(ctx context.Context, path string, local func()) ([]panel.MCPPeerEntry, []json.RawMessage) {
	peers := mcpListPeers(mcpPanelDataDir())
	raw := make([]json.RawMessage, len(peers))
	var wg sync.WaitGroup
	for i, p := range peers {
		wg.Go(func() { raw[i], _, _ = mcpReadPeer(ctx, p.ID, path) })
	}
	local()
	wg.Wait()
	return peers, raw
}

func (s *mcpServer) toolFleet(ctx context.Context) (any, error) {
	type snapshot struct {
		Host    panel.Host
		Tunnels []panel.Tunnel
		Kharej  []panel.Kharej
	}
	var primary snapshot
	peers, raw := mcpReadAll(ctx, "overview", func() { primary = snapshot{s.data.Host(), s.seedTunnels(), s.data.Exits()} })
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	entries := []map[string]any{}
	links := map[string][]string{}
	add := func(p panel.MCPPeerEntry, x snapshot, online bool) {
		e := s.readEntry(p)
		e["online"] = online
		entries = append(entries, e)
		if !online {
			return
		}
		e["version"] = x.Host.Version
		e["role"] = x.Host.Role
		e["ip"] = s.mask.MaskAddr(x.Host.IP)
		e["ip6"] = s.mask.MaskAddr(x.Host.IP6)
		e["host"] = s.mask.MaskHost(x.Host.Name)
		active := 0
		for _, t := range x.Tunnels {
			if t.Active {
				active++
			}
		}
		e["tunnels"] = len(x.Tunnels)
		e["active"] = active
		for _, k := range x.Kharej {
			host := strings.ToLower(strings.TrimSpace(k.Host))
			if host != "" && !slices.Contains(links[host], e["label"].(string)) {
				links[host] = append(links[host], e["label"].(string))
			}
		}
	}
	add(panel.MCPPeerEntry{Label: "Primary"}, primary, true)
	for i, p := range peers {
		var x *snapshot
		ok := json.Unmarshal(raw[i], &x) == nil && x != nil
		if ok {
			add(p, *x, true)
		} else {
			add(p, snapshot{}, false)
		}
	}
	exits := []map[string]any{}
	for _, host := range slices.Sorted(maps.Keys(links)) {
		exits = append(exits, map[string]any{"host": s.mask.MaskAddr(host), "entries": links[host]})
	}
	return map[string]any{"entries": entries, "exits": exits, "masked": s.mask.enabled}, nil
}

type mcpReadBytes [2]float64

func mcpReadSum[K comparable](m map[K]mcpReadBytes, k K, v mcpReadBytes) {
	a := m[k]
	m[k] = mcpReadBytes{a[0] + v[0], a[1] + v[1]}
}

type mcpReadTraffic struct {
	daily  map[string]mcpReadBytes
	hourly map[int64]mcpReadBytes
	rows   []map[string]any
}

func (s *mcpServer) toolTraffic(ctx context.Context, tunnel, entry string, days int) (any, error) {
	if days == 0 {
		days = 7
	}
	if days < 1 || days > 90 {
		return nil, errors.New("days must be between 1 and 90")
	}
	s.seedTunnels()
	tunnel = s.mask.ResolveTunnel(tunnel)
	path := "traffic?days=" + strconv.Itoa(days)
	tr := mcpReadTraffic{map[string]mcpReadBytes{}, map[int64]mcpReadBytes{}, []map[string]any{}}
	offline := []string{}
	addRows := func(label string, totals map[string]mcpReadBytes) {
		for _, n := range slices.Sorted(maps.Keys(totals)) {
			v := totals[n]
			tr.rows = append(tr.rows, map[string]any{"entry": label, "tunnel": s.mask.MaskTunnel(n), "down": v[0], "up": v[1]})
		}
	}
	var localErr error
	local := func() {
		totals := map[string]mcpReadBytes{}
		now := time.Now()
		from := now.AddDate(0, 0, -days).Truncate(24 * time.Hour).Unix()
		last48 := now.Add(-48 * time.Hour).Unix()
		localErr = mcpReadHistory(ctx, func(t int64, n string, v mcpReadBytes) {
			if t < from || tunnel != "" && tunnel != n {
				return
			}
			mcpReadSum(tr.daily, time.Unix(t, 0).Format(time.DateOnly), v)
			if t >= last48 {
				mcpReadSum(tr.hourly, t, v)
			}
			mcpReadSum(totals, n, v)
		})
		addRows("Primary", totals)
	}
	var peers []panel.MCPPeerEntry
	var raws []json.RawMessage
	switch entry {
	case "":
		local()
	case "all":
		peers, raws = mcpReadAll(ctx, path, local)
	default:
		raw, p, err := mcpReadPeer(ctx, entry, path)
		if err != nil {
			return nil, err
		}
		peers = []panel.MCPPeerEntry{p}
		raws = []json.RawMessage{raw}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if localErr != nil {
		return nil, errors.New("cannot read panel traffic history")
	}
	out := map[string]any{"days": days, "masked": s.mask.enabled}
	for i, p := range peers {
		var snap struct {
			Days []struct {
				Day     string
				Tunnels map[string]mcpReadBytes
			}
			Hours []struct {
				T    int64
				D, U float64
			}
		}
		meta := s.readEntry(p)
		label := meta["label"].(string)
		if json.Unmarshal(raws[i], &snap) != nil || snap.Days == nil && snap.Hours == nil {
			if entry != "all" {
				return nil, errors.New("invalid entry traffic response")
			}
			offline = append(offline, label)
			continue
		}
		if entry != "all" {
			out["entry"] = meta
		}
		totals := map[string]mcpReadBytes{}
		for _, d := range snap.Days {
			for n, v := range d.Tunnels {
				if tunnel != "" && tunnel != n {
					continue
				}
				mcpReadSum(tr.daily, d.Day, v)
				mcpReadSum(totals, n, v)
			}
		}
		if tunnel == "" {
			for _, h := range snap.Hours {
				mcpReadSum(tr.hourly, h.T, mcpReadBytes{h.D, h.U})
			}
		}
		addRows(label, totals)
	}
	daily, hourly := []map[string]any{}, []map[string]any{}
	for _, d := range slices.Sorted(maps.Keys(tr.daily)) {
		v := tr.daily[d]
		daily = append(daily, map[string]any{"day": d, "down": v[0], "up": v[1]})
	}
	if tunnel != "" && len(peers) > 0 {
		out["hourly_unavailable"] = true
	} else {
		for _, t := range slices.Sorted(maps.Keys(tr.hourly)) {
			v := tr.hourly[t]
			hourly = append(hourly, map[string]any{"t": t, "down": v[0], "up": v[1]})
		}
	}
	out["daily"] = daily
	out["hourly"] = hourly
	out["tunnels"] = tr.rows
	out["offline"] = offline
	return out, nil
}

// Read the panel's persisted buckets without starting its sampler or rewriting the store.
func mcpReadHistory(ctx context.Context, add func(int64, string, mcpReadBytes)) error {
	path := filepath.Join(mcpPanelDataDir(), "traffic.jsonl")
	f, err := os.Open(path)
	if err == nil {
		defer f.Close()
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var r struct {
				T    int64
				N    string
				D, U float64
			}
			if json.Unmarshal(sc.Bytes(), &r) == nil {
				add(r.T, r.N, mcpReadBytes{r.D, r.U})
			}
		}
		if err = sc.Err(); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	b, err := os.ReadFile(path + ".cur")
	if os.IsNotExist(err) {
		return nil
	}
	var cur struct {
		Hour int64
		Cur  map[string]mcpReadBytes
	}
	if err != nil {
		return err
	}
	if err = json.Unmarshal(b, &cur); err != nil {
		return err
	}
	for n, v := range cur.Cur {
		add(cur.Hour, n, v)
	}
	return nil
}

func (s *mcpServer) toolPorts(ctx context.Context, tunnel, entry string) (any, error) {
	if strings.TrimSpace(tunnel) == "" {
		return nil, errors.New("tunnel is required")
	}
	tunnels := s.seedTunnels()
	real := s.mask.ResolveTunnel(tunnel)
	if entry != "" {
		if real == "." || real == ".." {
			return nil, errors.New("invalid tunnel")
		}
		return s.forwardReadToEntry(ctx, entry, "tunnels/"+url.PathEscape(real)+"/ports")
	}
	if !slices.ContainsFunc(tunnels, func(t panel.Tunnel) bool { return t.Name == real }) {
		return nil, errors.New("unknown tunnel")
	}
	rows := []map[string]any{}
	failures := 0
	addrs := mcpReadMetrics(real)
	for _, addr := range addrs {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/ports", nil)
		if err != nil {
			failures++
			continue
		}
		resp, err := panelHTTP.Do(req)
		if err != nil {
			failures++
			continue
		}
		var ports map[string]portSnapshot
		err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&ports)
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK || ports == nil {
			failures++
			continue
		}
		for _, port := range slices.Sorted(maps.Keys(ports)) {
			p := ports[port]
			rows = append(rows, map[string]any{"port": s.mask.MaskText(port), "conns": p.ConnsActive, "rate_down": p.RateBpsDown, "rate_up": p.RateBpsUp, "down": p.BytesDownTotal, "up": p.BytesUpTotal, "rate_limit": p.RateLimitBps, "quota_used": p.QuotaUsed, "quota_limit": p.QuotaLimit, "period": p.QuotaPeriod, "exceeded": p.QuotaExceeded})
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if failures == len(addrs) {
		return nil, errors.New("port metrics unavailable")
	}
	return map[string]any{"tunnel": s.mask.MaskTunnel(real), "ports": rows, "unavailable_endpoints": failures}, nil
}

func (s *mcpServer) dispatchReadV2Tool(ctx context.Context, name string, args map[string]any) (any, bool, error) {
	if name != "fleet" && name != "traffic" && name != "ports" {
		return nil, false, nil
	}
	tunnel, tok := args["tunnel"].(string)
	entry, eok := args["entry"].(string)
	if args["tunnel"] != nil && !tok || args["entry"] != nil && !eok {
		return nil, true, errors.New("entry and tunnel must be strings")
	}
	var v any
	var err error
	switch name {
	case "fleet":
		v, err = s.toolFleet(ctx)
	case "traffic":
		days := 7
		if raw, ok := args["days"]; ok {
			switch d := raw.(type) {
			case int:
				days = d
			case float64:
				days = int(d)
				if float64(days) != d {
					days = 0
				}
			case json.Number:
				days, _ = strconv.Atoi(string(d))
			default:
				days = 0
			}
			if days < 1 || days > 90 {
				return nil, true, errors.New("days must be between 1 and 90")
			}
		}
		v, err = s.toolTraffic(ctx, tunnel, entry, days)
	case "ports":
		v, err = s.toolPorts(ctx, tunnel, entry)
	}
	return v, true, err
}
