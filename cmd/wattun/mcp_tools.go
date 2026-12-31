package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/JohnWatsoon/WatTunnel/cmd/wattun/mgr"
	"github.com/JohnWatsoon/WatTunnel/cmd/wattun/panel"
	"github.com/JohnWatsoon/WatTunnel/internal/sysutil"
	"github.com/JohnWatsoon/WatTunnel/wat"
)

// mcpOutage represents one outage record from the panel watchdog's outages.jsonl.
type mcpOutage struct {
	Tunnel string `json:"tunnel"`
	Start  int64  `json:"start"`
	End    int64  `json:"end"`
	Open   bool   `json:"open,omitempty"`
}

// mcpDataSource is the read-only data seam used by MCP tools so they can run against
// live WatTunnel state in production and deterministic fixtures in unit tests.
type mcpDataSource interface {
	Host() panel.Host
	Tunnels() []panel.Tunnel
	Stats(name string) (*mgr.Stats, error)
	BondPaths(name string) (string, []mgr.PathInfo)
	Doctor(name string) string
	Outages(days int) []mcpOutage
	Logs(name string, lines int) ([]string, error)
	DaemonLogs(lines int) ([]string, error)
	Exits() []panel.Kharej
	DaemonInfo() mgr.DaemonInfo
}

// liveMCPData reads live WatTunnel state via local interfaces/sockets without mutating
// files, making external HTTP IP lookups, running speedtests, or persisting claims.
type liveMCPData struct {
	be mgrBackend
}

// Host gathers local host and daemon telemetry strictly from local OS/kernel state
// (never triggering external HTTP IP lookups).
func (d liveMCPData) Host() panel.Host {
	h := panel.Host{
		Version: wat.Version,
		IP:      localNonLoopbackIPv4(),
		IP6:     sysutil.PublicIPv6(), // kernel netlink/routing table only, no network traffic
		Role:    mgr.ServerSide(),
	}
	h.Name, _ = os.Hostname()
	hostRes(&h)
	h.ClockNTP = clockSynced()
	h.CPUPct, h.WatCPUPct, h.WatMemMB, h.WatProcs = cpuUse()
	if di := mgr.DaemonStatusInfo(); di.Active {
		h.EngineMode = "single"
		h.DaemonStale = di.Stale
		h.DaemonRunning = di.Running
		h.DaemonTunnels = di.Tunnels
	} else {
		h.EngineMode = "per-unit"
	}
	return h
}

// localNonLoopbackIPv4 returns the first non-loopback IPv4 address assigned to a local
// interface (preferring globally routable addresses), without making any network calls.
func localNonLoopbackIPv4() string {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	var fallback string
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok || ipNet.IP == nil {
			continue
		}
		ip4 := ipNet.IP.To4()
		if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() || ip4.IsUnspecified() {
			continue
		}
		if !ip4.IsPrivate() {
			return ip4.String()
		}
		if fallback == "" {
			fallback = ip4.String()
		}
	}
	return fallback
}

func (d liveMCPData) Tunnels() []panel.Tunnel {
	dropTunnels()
	return d.be.Tunnels()
}

func (d liveMCPData) Stats(name string) (*mgr.Stats, error) {
	addrs := activeMetricsAddrs(name)
	if len(addrs) == 0 {
		return nil, fmt.Errorf("no active metrics endpoint for tunnel")
	}
	var primary *mgr.Stats
	for _, a := range addrs {
		st, err := mgr.FetchStats(a)
		if err != nil {
			continue
		}
		if primary == nil || (st.Alive && !primary.Alive) {
			primary = st
		}
	}
	if primary == nil {
		return nil, fmt.Errorf("metrics endpoint unreachable")
	}
	return primary, nil
}

func (d liveMCPData) BondPaths(name string) (string, []mgr.PathInfo) {
	return mgr.BondPaths(name)
}

func (d liveMCPData) Doctor(name string) string {
	mgr.InitColor(false, 0)
	var buf bytes.Buffer
	// Pass a non-nil no-op SpeedTest: leaving SpeedTest nil in mgr.DoctorIO would
	// invoke SpeedTestDefault (10 MB each way), violating MCP's read-only guarantee.
	mgr.Doctor(name, &mgr.DoctorIO{
		Out:       &buf,
		SpeedTest: func(string) {},
	})
	return strings.TrimSpace(buf.String())
}

func (d liveMCPData) Outages(days int) []mcpOutage {
	path := filepath.Join("/var/lib", mgr.P.Prefix, "panel", "outages.jsonl")
	return readOutagesFile(path, days, time.Now())
}

// readOutagesFile parses outages.jsonl read-only, filtering to the last `days` days (newest first).
func readOutagesFile(path string, days int, now time.Time) []mcpOutage {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	cut := now.AddDate(0, 0, -days).Unix()
	var out []mcpOutage
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		var o mcpOutage
		if json.Unmarshal(sc.Bytes(), &o) == nil && o.End >= cut {
			out = append(out, o)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Start > out[j].Start })
	return out
}

func (d liveMCPData) Logs(name string, lines int) ([]string, error) {
	return runJournalLines(mgr.Unit(name), lines)
}

func (d liveMCPData) DaemonLogs(lines int) ([]string, error) {
	unit := mgr.P.DaemonUnit
	if unit == "" {
		unit = "wattund.service"
	}
	return runJournalLines(unit, lines)
}

func runJournalLines(unit string, lines int) ([]string, error) {
	out, err := exec.Command("journalctl", "-u", unit, "-n", strconv.Itoa(lines), "--no-pager", "-o", "short-iso").Output()
	if err != nil {
		return nil, fmt.Errorf("journalctl failed for %s: %w", unit, err)
	}
	s := strings.TrimRight(string(out), "\n")
	if s == "" {
		return []string{}, nil
	}
	return strings.Split(s, "\n"), nil
}

// Exits queries paired exit (Kharej) servers strictly through already-running local unit
// Scepter control sockets (never spawning one-shot dials or calling keepClaim).
func (d liveMCPData) Exits() []panel.Kharej {
	byHost := map[string]*panel.Kharej{}
	var order []string
	names := mgr.ManagedTunnels()
	sort.SliceStable(names, func(i, j int) bool {
		return mgr.ExplicitPaired(names[i]) && !mgr.ExplicitPaired(names[j])
	})
	for _, n := range names {
		if mgr.Role(n) != "Iran" || !mgr.IsPaired(n) {
			continue
		}
		host := mgr.PairHost(n)
		if host == "" {
			host = learnedHost(n)
		}
		k := byHost[host]
		if k == nil {
			k = &panel.Kharej{Host: host, Tunnels: []panel.RemoteTunnel{}}
			byHost[host] = k
			order = append(order, host)
		}
		if mgr.IsLinkTunnel(n) {
			k.Link = n
			k.Via = append([]string{n}, k.Via...)
		} else {
			k.Via = append(k.Via, n)
		}
	}
	var units []string
	for _, k := range byHost {
		for _, via := range k.Via {
			units = append(units, mgr.Unit(via))
		}
	}
	st := mgr.UnitStates(units)
	out := make([]panel.Kharej, 0, len(order))
	for _, h := range order {
		k := byHost[h]
		for _, via := range k.Via {
			if !st[mgr.Unit(via)].Active {
				continue
			}
			if err := askKharejReadOnlySock(k, via); err != nil {
				k.Err = err.Error()
				continue
			}
			k.Online, k.Err, k.Seen = true, "", time.Now().Unix()
			if k.Link == "" {
				seenT := map[string]bool{}
				for _, t := range k.Tunnels {
					seenT[t.Name] = true
				}
				for _, v := range k.Via {
					if v == via || !st[mgr.Unit(v)].Active {
						continue
					}
					for _, rt := range askKharejListReadOnlySock(v) {
						if !seenT[rt.Name] {
							seenT[rt.Name] = true
							k.Tunnels = append(k.Tunnels, rt)
						}
					}
				}
			}
			remoteNames := make([]string, 0, len(k.Tunnels))
			for _, t := range k.Tunnels {
				remoteNames = append(remoteNames, t.Name)
			}
			k.Twins = map[string]string{}
			for _, v := range k.Via {
				if twin := mgr.CachedKharejTwin(v, remoteNames); twin != "" {
					k.Twins[v] = twin
					for _, t := range k.Tunnels {
						if t.Name == twin {
							if bad := mgr.PortsNotAllowed(v, t.Ports); len(bad) > 0 {
								if k.Blocked == nil {
									k.Blocked = map[string]string{}
								}
								k.Blocked[v] = strings.Join(bad, ",")
							}
						}
					}
				}
			}
			break
		}
		if !k.Online && k.Err == "" {
			k.Err = "no running tunnel control socket to this server"
		}
		out = append(out, *k)
	}
	return out
}

// scepterCallReadOnlySock calls a read-only Scepter RPC strictly over a running unit's
// local Unix control socket. It never spawns a subprocess, never dials a one-shot tunnel,
// and never writes pairing claims to disk.
func scepterCallReadOnlySock(via, cmd string) (mgr.ScepterResult, error) {
	sock := scepterSockPath(filepath.Join(mgr.P.Conf, via+".yml"))
	var buf bytes.Buffer
	if err := scepterCallSock(sock, cmd, nil, "", &buf); err != nil {
		if errors.Is(err, errNoSock) {
			return mgr.ScepterResult{}, fmt.Errorf("no active pairing control socket")
		}
		return mgr.ScepterResult{}, err
	}
	var res mgr.ScepterResult
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var env struct {
			Code   int            `json:"code"`
			Params map[string]any `json:"params"`
		}
		if err := json.Unmarshal([]byte(line), &env); err == nil {
			res.Code = env.Code
			res.Params = env.Params
		}
	}
	return res, nil
}

func askKharejReadOnlySock(k *panel.Kharej, via string) error {
	kharejMu.Lock()
	defer kharejMu.Unlock()
	r, err := scepterCallReadOnlySock(via, "scepter.hello")
	if err != nil {
		return err
	}
	if r.Code != wat.CodeOK {
		return fmt.Errorf("exit server refused (code %d)", r.Code)
	}
	k.Version, _ = r.Params["ver"].(string)
	k.Caps, _ = r.Params["caps"].(string)
	if m, ok := r.Params["host"].(map[string]any); ok {
		f := func(key string) float64 { v, _ := m[key].(float64); return v }
		cpuPct := -1.0
		if v, ok := m["cpu_pct"].(float64); ok {
			cpuPct = v
		}
		engMode := ""
		if dm, ok := m["daemon"].(bool); ok {
			if dm {
				engMode = "single"
			} else {
				engMode = "per-unit"
			}
		}
		opt := func(key string) float64 {
			if v, ok := m[key].(float64); ok {
				return v
			}
			return -1
		}
		ip6, _ := m["ip6"].(string)
		k.Res = &panel.Host{
			IP6:   ip6,
			MemMB: f("mem_mb"), SwapPct: opt("swap_pct"), SwapMB: f("swap_mb"), NetRx: opt("net_rx"), NetTx: opt("net_tx"),
			Load1: f("load1"), CPUs: int(f("cpus")), MemPct: f("mem_pct"), DiskPct: f("disk_pct"), Uptime: int64(f("uptime_s")),
			CPUPct: cpuPct, WatCPUPct: f("wat_cpu_pct"), WatMemMB: f("wat_mem_mb"), WatProcs: int(f("wat_procs")),
			EngineMode: engMode,
		}
		if ip, _ := m["ip"].(string); ip != "" && mgr.PairHost(via) == "" {
			learnMu.Lock()
			learned[via] = ip
			learnMu.Unlock()
		}
	}
	r, err = scepterCallReadOnlySock(via, "tunnels.list")
	if err != nil {
		return err
	}
	k.Tunnels = parseRemoteTunnels(r)
	return nil
}

func askKharejListReadOnlySock(via string) []panel.RemoteTunnel {
	kharejMu.Lock()
	defer kharejMu.Unlock()
	r, err := scepterCallReadOnlySock(via, "tunnels.list")
	if err != nil {
		return nil
	}
	return parseRemoteTunnels(r)
}

func (d liveMCPData) DaemonInfo() mgr.DaemonInfo { return mgr.DaemonStatusInfo() }

// ---- MCP Tool Definitions ----

type mcpToolDef struct {
	Name        string             `json:"name"`
	Description string             `json:"description"`
	InputSchema map[string]any     `json:"inputSchema"`
	Annotations *mcpToolAnnotation `json:"annotations,omitempty"`
}

type mcpToolAnnotation struct {
	ReadOnlyHint    bool `json:"readOnlyHint"`
	DestructiveHint bool `json:"destructiveHint"`
	IdempotentHint  bool `json:"idempotentHint"`
	OpenWorldHint   bool `json:"openWorldHint"`
}

func readOnlyAnn() *mcpToolAnnotation {
	return &mcpToolAnnotation{
		ReadOnlyHint:    true,
		DestructiveHint: false,
		IdempotentHint:  true,
		OpenWorldHint:   false,
	}
}

func mcpToolsList() []mcpToolDef {
	entryProp := map[string]any{
		"type":        "string",
		"description": "Optional peer entry ID or label (omit for this local/primary host).",
	}
	defs := []mcpToolDef{
		{
			Name:        "status",
			Description: "Read-only overview of the WatTunnel host and all configured tunnels (running/stopped state, role, carrier, ports, uptime, peer summary, IP roles, src-pool, active local IP).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"entry": entryProp,
				},
				"additionalProperties": false,
			},
			Annotations: readOnlyAnn(),
		},
		{
			Name:        "stats",
			Description: "Read-only live tunnel telemetry: throughput rate, RTT/min RTT, packet loss, retransmits, streams, connections, active local IP, and bonded carrier path breakdown with per-leg src_ip.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tunnel": map[string]any{
						"type":        "string",
						"description": "Optional tunnel name (or masked alias like tunnel-1). Omit to fetch stats for all active tunnels.",
					},
					"entry": entryProp,
				},
				"additionalProperties": false,
			},
			Annotations: readOnlyAnn(),
		},
		{
			Name:        "doctor",
			Description: "Read-only diagnostics, single-daemon status, tunnel health checks, and recent outage watchdog history.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tunnel": map[string]any{
						"type":        "string",
						"description": "Optional tunnel name (or masked alias like tunnel-1). Omit to inspect all tunnels.",
					},
					"outage_days": map[string]any{
						"type":        "integer",
						"description": "Number of days of outage watchdog history to include (1-90, default 7).",
						"minimum":     1,
						"maximum":     90,
					},
					"entry": entryProp,
				},
				"additionalProperties": false,
			},
			Annotations: readOnlyAnn(),
		},
		{
			Name:        "logs",
			Description: "Read-only recent journal logs for a tunnel or the WatTunnel daemon supervisor (line count safely capped at 200).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"tunnel": map[string]any{
						"type":        "string",
						"description": "Optional tunnel name (or masked alias like tunnel-1). Omit to read daemon supervisor logs.",
					},
					"lines": map[string]any{
						"type":        "integer",
						"description": "Number of recent log lines to return (1-200, default 50).",
						"minimum":     1,
						"maximum":     200,
					},
					"entry": entryProp,
				},
				"additionalProperties": false,
			},
			Annotations: readOnlyAnn(),
		},
		{
			Name:        "exits",
			Description: "Read-only status of paired exit (Kharej) servers, their remote tunnels, and host metrics via Scepter pairing.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{},
				"additionalProperties": false,
			},
			Annotations: readOnlyAnn(),
		},
	}
	defs = append(defs, mcpReadV2ToolDefs()...)
	defs = append(defs, mcpControlToolDefs()...)
	return defs
}

// seedTunnels ensures deterministic tunnel-1..N ordering and registers local/peer hostnames
// before any tool runs so free-text outputs (logs, doctor) redact them consistently.
func (s *mcpServer) seedTunnels() []panel.Tunnel {
	if localHost, err := os.Hostname(); err == nil && localHost != "" {
		s.mask.RegisterHost(localHost)
	}
	if h := s.data.Host(); h.Name != "" {
		s.mask.RegisterHost(h.Name)
	}
	tunnels := s.data.Tunnels()
	names := make([]string, 0, len(tunnels))
	for _, t := range tunnels {
		names = append(names, t.Name)
		if t.Peer != "" {
			// Register non-IP peer hostnames so they are masked in free-text logs too.
			s.mask.MaskAddr(t.Peer)
		}
	}
	s.mask.RegisterTunnels(names)
	return tunnels
}

func (s *mcpServer) toolStatus(rawArgs json.RawMessage) (any, error) {
	var args struct {
		Entry string `json:"entry"`
	}
	if len(rawArgs) > 0 && string(rawArgs) != "null" {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
	}
	if e := strings.TrimSpace(args.Entry); e != "" {
		return s.forwardReadToEntry(context.Background(), e, "overview")
	}
	tunnels := s.seedTunnels()
	h := s.data.Host()

	type tunnelOut struct {
		Name     string   `json:"name"`
		Role     string   `json:"role"`
		Carrier  string   `json:"carrier"`
		Reverse  bool     `json:"reverse"`
		Active   bool     `json:"active"`
		Enabled  bool     `json:"enabled"`
		Paired   bool     `json:"paired"`
		Auto     bool     `json:"auto"`
		Uptime   string   `json:"uptime,omitempty"`
		Restarts int      `json:"restarts"`
		Peer     string   `json:"peer,omitempty"`
		Ports    []string `json:"ports,omitempty"`
	}

	var list []tunnelOut
	activeCount, pairedCount := 0, 0
	for _, t := range tunnels {
		if t.Active {
			activeCount++
		}
		if t.Paired {
			pairedCount++
		}
		ports := make([]string, len(t.Ports))
		for i, port := range t.Ports {
			ports[i] = s.mask.MaskText(port)
		}
		list = append(list, tunnelOut{
			Name:     s.mask.MaskTunnel(t.Name),
			Role:     t.Role,
			Carrier:  t.Carrier,
			Reverse:  t.Reverse,
			Active:   t.Active,
			Enabled:  t.Enabled,
			Paired:   t.Paired,
			Auto:     t.Auto,
			Uptime:   t.Uptime,
			Restarts: t.Restarts,
			Peer:     s.mask.MaskAddr(t.Peer),
			Ports:    ports,
		})
	}
	if list == nil {
		list = []tunnelOut{}
	}

	base := map[string]any{
		"masked": s.mask.enabled,
		"host": map[string]any{
			"name":           s.mask.MaskHost(h.Name),
			"version":        h.Version,
			"role":           h.Role,
			"ip":             s.mask.MaskAddr(h.IP),
			"ip6":            s.mask.MaskAddr(h.IP6),
			"engine_mode":    h.EngineMode,
			"daemon_running": h.DaemonRunning,
			"daemon_tunnels": h.DaemonTunnels,
			"daemon_stale":   h.DaemonStale,
			"cpus":           h.CPUs,
			"cpu_pct":        h.CPUPct,
			"wat_cpu_pct":    h.WatCPUPct,
			"mem_pct":        h.MemPct,
			"wat_mem_mb":     h.WatMemMB,
			"disk_pct":       h.DiskPct,
			"load1":          h.Load1,
			"uptime_s":       h.Uptime,
			"clock_ntp":      h.ClockNTP,
		},
		"summary": map[string]any{
			"total":   len(tunnels),
			"active":  activeCount,
			"stopped": len(tunnels) - activeCount,
			"paired":  pairedCount,
		},
		"tunnels": list,
	}
	return s.enrichStatusPayload(base, tunnels), nil
}

func (s *mcpServer) toolStats(rawArgs json.RawMessage) (any, error) {
	var args struct {
		Tunnel string `json:"tunnel"`
		Entry  string `json:"entry"`
	}
	if len(rawArgs) > 0 && string(rawArgs) != "null" {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
	}
	if e := strings.TrimSpace(args.Entry); e != "" {
		if args.Tunnel != "" {
			return s.forwardReadToEntry(context.Background(), e, "tunnels/"+url.PathEscape(args.Tunnel)+"/paths")
		}
		return s.forwardReadToEntry(context.Background(), e, "overview")
	}

	tunnels := s.seedTunnels()
	var selected []panel.Tunnel
	if args.Tunnel != "" {
		real := s.mask.ResolveTunnel(args.Tunnel)
		found := false
		for _, t := range tunnels {
			if t.Name == real {
				selected = append(selected, t)
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("tunnel not found: %s", args.Tunnel)
		}
	} else {
		selected = tunnels
	}

	type carrierOut struct {
		Name   string  `json:"name"`
		Alive  bool    `json:"alive"`
		Muted  bool    `json:"muted"`
		SRTTms float64 `json:"srtt_ms"`
		Share  float64 `json:"share"`
		Sent   int64   `json:"sent"`
		Acked  int64   `json:"acked"`
		Lost   int64   `json:"lost"`
	}
	type statsOut struct {
		Name          string         `json:"name"`
		Active        bool           `json:"active"`
		Alive         bool           `json:"alive"`
		Carrier       string         `json:"carrier"`
		Version       string         `json:"version,omitempty"`
		RTTms         float64        `json:"rtt_ms"`
		MinRTTms      float64        `json:"min_rtt_ms"`
		LossPct       float64        `json:"loss_pct"`
		RateBps       float64        `json:"rate_bps"`
		CeilingBps    float64        `json:"ceiling_bps,omitempty"`
		BytesIn       string         `json:"bytes_in,omitempty"`
		BytesOut      string         `json:"bytes_out,omitempty"`
		PktsIn        int64          `json:"pkts_in"`
		PktsOut       int64          `json:"pkts_out"`
		Retrans       int64          `json:"retrans"`
		Inflight      int64          `json:"inflight"`
		Streams       int64          `json:"streams"`
		Sessions      int64          `json:"sessions"`
		SessionsUp    int64          `json:"sessions_up"`
		ConnsActive   int64          `json:"conns_active"`
		LastRxAgeMs   float64        `json:"last_rx_age_ms"`
		FecState      string         `json:"fec_state,omitempty"`
		FilterProfile string         `json:"filter_profile,omitempty"`
		KernFwd       string           `json:"kernel_forward,omitempty"`
		KernFwdWhy    string           `json:"kernel_forward_why,omitempty"`
		ActiveLocalIP string           `json:"active_local_ip,omitempty"`
		BondMode      string           `json:"bond_mode,omitempty"`
		BondPaths     []map[string]any `json:"bond_paths,omitempty"`
		Carriers      []carrierOut     `json:"carriers,omitempty"`
		Error         string           `json:"error,omitempty"`
	}

	out := make([]statsOut, 0, len(selected))
	for _, t := range selected {
		item := statsOut{
			Name:    s.mask.MaskTunnel(t.Name),
			Active:  t.Active,
			Carrier: t.Carrier,
		}
		if !t.Active {
			item.Error = "tunnel is stopped"
			out = append(out, item)
			continue
		}
		st, err := s.data.Stats(t.Name)
		if err != nil {
			item.Error = s.mask.MaskText(err.Error())
			out = append(out, item)
			continue
		}
		item.Alive = st.Alive
		item.Version = st.Version
		item.RTTms = st.RTTms
		item.MinRTTms = st.MinRTT
		item.LossPct = st.LossPct
		item.RateBps = st.RateBps
		item.CeilingBps = st.CeilingBps
		item.BytesIn = st.BytesIn
		item.BytesOut = st.BytesOut
		item.PktsIn = st.PktsIn
		item.PktsOut = st.PktsOut
		item.Retrans = st.Retrans
		item.Inflight = st.Inflight
		item.Streams = st.Streams
		item.Sessions = st.Sessions
		item.SessionsUp = st.SessionsUp
		item.ConnsActive = st.ConnsActive
		item.LastRxAgeMs = st.LastRxAgeMs
		item.FecState = st.FecState
		item.FilterProfile = st.FilterProfile
		item.KernFwd = st.KernFwd
		item.KernFwdWhy = s.mask.MaskText(st.KernFwdWhy)
		for _, c := range st.Carriers {
			item.Carriers = append(item.Carriers, carrierOut{
				Name:   c.Name,
				Alive:  c.Alive,
				Muted:  c.Muted,
				SRTTms: c.SRTTms,
				Share:  c.Share,
				Sent:   c.Sent,
				Acked:  c.Acked,
				Lost:   c.Lost,
			})
		}
		if strings.Contains(t.Carrier, "+") {
			mode, paths := s.data.BondPaths(t.Name)
			item.BondMode = mode
			activeIP, enriched := s.enrichPathStats(t.Name, paths)
			item.ActiveLocalIP = activeIP
			item.BondPaths = enriched
		} else {
			activeIP, _ := s.enrichPathStats(t.Name, nil)
			item.ActiveLocalIP = activeIP
		}
		out = append(out, item)
	}

	return map[string]any{
		"masked":  s.mask.enabled,
		"tunnels": out,
	}, nil
}

func (s *mcpServer) toolDoctor(rawArgs json.RawMessage) (any, error) {
	var args struct {
		Tunnel     string `json:"tunnel"`
		OutageDays int    `json:"outage_days"`
		Entry      string `json:"entry"`
	}
	if len(rawArgs) > 0 && string(rawArgs) != "null" {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
	}
	if e := strings.TrimSpace(args.Entry); e != "" {
		return s.forwardReadToEntry(context.Background(), e, "overview")
	}
	days := args.OutageDays
	if days <= 0 {
		days = 7
	}
	if days > 90 {
		days = 90
	}

	tunnels := s.seedTunnels()
	var selected []panel.Tunnel
	var filterReal string
	if args.Tunnel != "" {
		filterReal = s.mask.ResolveTunnel(args.Tunnel)
		found := false
		for _, t := range tunnels {
			if t.Name == filterReal {
				selected = append(selected, t)
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("tunnel not found: %s", args.Tunnel)
		}
	} else {
		selected = tunnels
	}

	type checkOut struct {
		Tunnel  string `json:"tunnel"`
		Active  bool   `json:"active"`
		Role    string `json:"role"`
		Carrier string `json:"carrier"`
		Report  string `json:"report"`
	}
	checks := make([]checkOut, 0, len(selected))
	for _, t := range selected {
		rep := s.data.Doctor(t.Name)
		checks = append(checks, checkOut{
			Tunnel:  s.mask.MaskTunnel(t.Name),
			Active:  t.Active,
			Role:    t.Role,
			Carrier: t.Carrier,
			Report:  s.mask.MaskText(rep),
		})
	}

	type outageOut struct {
		Tunnel    string `json:"tunnel"`
		Start     int64  `json:"start"`
		End       int64  `json:"end"`
		DurationS int64  `json:"duration_s"`
		Open      bool   `json:"open,omitempty"`
	}
	rawOutages := s.data.Outages(days)
	outages := make([]outageOut, 0, len(rawOutages))
	for _, o := range rawOutages {
		if filterReal != "" && o.Tunnel != filterReal {
			continue
		}
		dur := o.End - o.Start
		if dur < 0 {
			dur = 0
		}
		outages = append(outages, outageOut{
			Tunnel:    s.mask.MaskTunnel(o.Tunnel),
			Start:     o.Start,
			End:       o.End,
			DurationS: dur,
			Open:      o.Open,
		})
	}

	di := s.data.DaemonInfo()
	return map[string]any{
		"masked":      s.mask.enabled,
		"outage_days": days,
		"daemon": map[string]any{
			"active":   di.Active,
			"stale":    di.Stale,
			"pid":      di.PID,
			"version":  di.Version,
			"uptime_s": di.Uptime,
			"running":  di.Running,
			"tunnels":  di.Tunnels,
		},
		"checks":  checks,
		"outages": outages,
	}, nil
}

const (
	mcpDefaultLogLines = 50
	mcpMaxLogLines     = 200
)

func (s *mcpServer) toolLogs(rawArgs json.RawMessage) (any, error) {
	var args struct {
		Tunnel string `json:"tunnel"`
		Lines  int    `json:"lines"`
		Entry  string `json:"entry"`
	}
	if len(rawArgs) > 0 && string(rawArgs) != "null" {
		if err := json.Unmarshal(rawArgs, &args); err != nil {
			return nil, fmt.Errorf("invalid arguments: %w", err)
		}
	}
	lines := args.Lines
	if lines <= 0 {
		lines = mcpDefaultLogLines
	}
	if lines > mcpMaxLogLines {
		lines = mcpMaxLogLines
	}
	if e := strings.TrimSpace(args.Entry); e != "" {
		if args.Tunnel != "" {
			return s.forwardReadToEntry(context.Background(), e, fmt.Sprintf("tunnels/%s/logs?n=%d", url.PathEscape(args.Tunnel), lines))
		}
		return s.forwardReadToEntry(context.Background(), e, fmt.Sprintf("logs?n=%d", lines))
	}

	tunnels := s.seedTunnels()
	var (
		rawLines []string
		err      error
		source   string
	)
	if args.Tunnel != "" {
		real := s.mask.ResolveTunnel(args.Tunnel)
		found := false
		for _, t := range tunnels {
			if t.Name == real {
				found = true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("tunnel not found: %s", args.Tunnel)
		}
		source = "tunnel:" + s.mask.MaskTunnel(real)
		rawLines, err = s.data.Logs(real, lines)
	} else {
		source = "daemon"
		rawLines, err = s.data.DaemonLogs(lines)
	}
	if err != nil {
		return nil, err
	}

	if len(rawLines) > mcpMaxLogLines {
		rawLines = rawLines[len(rawLines)-mcpMaxLogLines:]
	}
	masked := make([]string, len(rawLines))
	for i, l := range rawLines {
		masked[i] = s.mask.MaskText(l)
	}

	return map[string]any{
		"masked":          s.mask.enabled,
		"source":          source,
		"lines_requested": lines,
		"lines_returned":  len(masked),
		"lines":           masked,
	}, nil
}

func (s *mcpServer) toolExits() (any, error) {
	s.seedTunnels()
	exits := s.data.Exits()

	type remoteTunOut struct {
		Name    string `json:"name"`
		Carrier string `json:"carrier"`
		Ports   string `json:"ports,omitempty"`
		State   string `json:"state"`
		Health  string `json:"health,omitempty"`
	}
	type exitOut struct {
		Host        string            `json:"host"`
		Online      bool              `json:"online"`
		Version     string            `json:"version,omitempty"`
		Caps        string            `json:"caps,omitempty"`
		Link        string            `json:"link,omitempty"`
		Via         []string          `json:"via,omitempty"`
		Seen        int64             `json:"seen,omitempty"`
		Error       string            `json:"error,omitempty"`
		HostMetrics map[string]any    `json:"host_metrics,omitempty"`
		Tunnels     []remoteTunOut    `json:"tunnels"`
		Twins       map[string]string `json:"twins,omitempty"`
		Blocked     map[string]string `json:"blocked,omitempty"`
	}

	out := make([]exitOut, 0, len(exits))
	for _, k := range exits {
		e := exitOut{
			Host:    s.mask.MaskAddr(k.Host),
			Online:  k.Online,
			Version: k.Version,
			Caps:    k.Caps,
			Link:    s.mask.MaskTunnel(k.Link),
			Seen:    k.Seen,
			Error:   s.mask.MaskText(k.Err),
			Tunnels: make([]remoteTunOut, 0, len(k.Tunnels)),
		}
		for _, v := range k.Via {
			e.Via = append(e.Via, s.mask.MaskTunnel(v))
		}
		if k.Res != nil {
			e.HostMetrics = map[string]any{
				"ip6":         s.mask.MaskAddr(k.Res.IP6),
				"cpus":        k.Res.CPUs,
				"cpu_pct":     k.Res.CPUPct,
				"wat_cpu_pct": k.Res.WatCPUPct,
				"wat_mem_mb":  k.Res.WatMemMB,
				"wat_procs":   k.Res.WatProcs,
				"mem_pct":     k.Res.MemPct,
				"mem_mb":      k.Res.MemMB,
				"swap_pct":    k.Res.SwapPct,
				"disk_pct":    k.Res.DiskPct,
				"load1":       k.Res.Load1,
				"uptime_s":    k.Res.Uptime,
				"engine_mode": k.Res.EngineMode,
			}
		}
		for _, rt := range k.Tunnels {
			e.Tunnels = append(e.Tunnels, remoteTunOut{
				Name:    s.mask.MaskTunnel(rt.Name),
				Carrier: rt.Carrier,
				Ports:   s.mask.MaskText(rt.Ports),
				State:   rt.State,
				Health:  rt.Health,
			})
		}
		if len(k.Twins) > 0 {
			e.Twins = make(map[string]string, len(k.Twins))
			for local, remote := range k.Twins {
				e.Twins[s.mask.MaskTunnel(local)] = s.mask.MaskTunnel(remote)
			}
		}
		if len(k.Blocked) > 0 {
			e.Blocked = make(map[string]string, len(k.Blocked))
			for local, ports := range k.Blocked {
				e.Blocked[s.mask.MaskTunnel(local)] = ports
			}
		}
		out = append(out, e)
	}

	return map[string]any{
		"masked": s.mask.enabled,
		"exits":  out,
	}, nil
}
