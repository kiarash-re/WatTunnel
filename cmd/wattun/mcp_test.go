package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JohnWatsoon/WatTunnel/cmd/wattun/mgr"
	"github.com/JohnWatsoon/WatTunnel/cmd/wattun/panel"
)

type fakeMCPData struct {
	host       panel.Host
	tunnels    []panel.Tunnel
	stats      map[string]*mgr.Stats
	bondMode   map[string]string
	bondPaths  map[string][]mgr.PathInfo
	doctor     map[string]string
	outages    []mcpOutage
	logs       map[string][]string
	daemonLogs []string
	exits      []panel.Kharej
	daemon     mgr.DaemonInfo

	lastLogsReq int
	lastDaysReq int
}

func (f *fakeMCPData) Host() panel.Host        { return f.host }
func (f *fakeMCPData) Tunnels() []panel.Tunnel { return f.tunnels }
func (f *fakeMCPData) Stats(name string) (*mgr.Stats, error) {
	if st, ok := f.stats[name]; ok {
		return st, nil
	}
	return nil, os.ErrNotExist
}
func (f *fakeMCPData) BondPaths(name string) (string, []mgr.PathInfo) {
	return f.bondMode[name], f.bondPaths[name]
}
func (f *fakeMCPData) Doctor(name string) string { return f.doctor[name] }
func (f *fakeMCPData) Outages(days int) []mcpOutage {
	f.lastDaysReq = days
	return f.outages
}
func (f *fakeMCPData) Logs(name string, lines int) ([]string, error) {
	f.lastLogsReq = lines
	l := f.logs[name]
	if len(l) > lines {
		l = l[len(l)-lines:]
	}
	return l, nil
}
func (f *fakeMCPData) DaemonLogs(lines int) ([]string, error) {
	f.lastLogsReq = lines
	l := f.daemonLogs
	if len(l) > lines {
		l = l[len(l)-lines:]
	}
	return l, nil
}
func (f *fakeMCPData) Exits() []panel.Kharej      { return f.exits }
func (f *fakeMCPData) DaemonInfo() mgr.DaemonInfo { return f.daemon }

func sampleMCPFixture() *fakeMCPData {
	return &fakeMCPData{
		host: panel.Host{
			Name:          "iran-edge-01",
			Version:       "5.0.2",
			Role:          "Iran",
			IP:            "198.51.100.10",
			IP6:           "2001:db8:85a3::1",
			EngineMode:    "single",
			DaemonRunning: 1,
			DaemonTunnels: 2,
			CPUs:          4,
			CPUPct:        12.5,
			WatCPUPct:     3.2,
			MemPct:        40.0,
			WatMemMB:      64.5,
			DiskPct:       22.0,
			Load1:         0.42,
			Uptime:        86400,
			ClockNTP:      true,
		},
		tunnels: []panel.Tunnel{
			// Deliberately unsorted to verify deterministic sorted aliasing (alpha-de -> tunnel-1, zeta-nl -> tunnel-2).
			{
				Name:     "zeta-nl",
				Role:     "Iran",
				Carrier:  "wss",
				Active:   false,
				Enabled:  false,
				Paired:   false,
				Uptime:   "",
				Restarts: 2,
				Peer:     "cdn.secret-domain.example:443",
				Ports:    []string{"8443->443"},
			},
			{
				Name:     "alpha-de",
				Role:     "Iran",
				Carrier:  "icmp+tls",
				Active:   true,
				Enabled:  true,
				Paired:   true,
				Uptime:   "2h",
				Restarts: 0,
				Peer:     "203.0.113.55:443",
				Ports:    []string{"20030->20030", "53/udp->53/udp"},
			},
		},
		stats: map[string]*mgr.Stats{
			"alpha-de": {
				Version:       "5.0.2",
				Alive:         true,
				RTTms:         42.5,
				MinRTT:        38.1,
				LossPct:       0.4,
				RateBps:       15_000_000,
				BytesIn:       "123456789",
				BytesOut:      "987654321",
				PktsIn:        10000,
				PktsOut:       12000,
				Retrans:       45,
				Streams:       12,
				ConnsActive:   16,
				FecState:      "off",
				FilterProfile: "seq",
				Carriers: []mgr.Carrier{
					{Name: "icmp", Alive: true, SRTTms: 41.0, Share: 0.4, Sent: 4000, Acked: 3990, Lost: 10},
					{Name: "tls", Alive: true, SRTTms: 44.0, Share: 0.6, Sent: 8000, Acked: 7965, Lost: 35},
				},
			},
		},
		bondMode: map[string]string{"alpha-de": "adaptive"},
		bondPaths: map[string][]mgr.PathInfo{
			"alpha-de": {
				{Name: "icmp", Alive: true, RTT: "41.0", Loss: "0.2", Share: "40"},
				{Name: "tls", Alive: true, RTT: "44.0", Loss: "0.4", Share: "60"},
			},
		},
		doctor: map[string]string{
			"alpha-de": "Service running (wattun@alpha-de)\nPing 203.0.113.55 reachable\nLink CONNECTED RTT 42.5 ms",
			"zeta-nl":  "Service stopped for wattun@zeta-nl",
		},
		outages: []mcpOutage{
			{Tunnel: "alpha-de", Start: 1700000000, End: 1700000120},
			{Tunnel: "zeta-nl", Start: 1700001000, End: 1700001300, Open: true},
		},
		logs: map[string][]string{
			"alpha-de": {
				"2026-12-30T12:34:56+0000 iran-edge-01 wattun[123]: unit wattun@alpha-de connected to 203.0.113.55:443 ([2001:db8:85a3::8a2e:370:7334]:443) via cdn.secret-domain.example",
				`2026-12-30T12:35:01+0000 iran-edge-01 wattun[123]: loaded key=MySuperSecretKey psk: TopSecret99 token=BearerTok wat1:abc123.def456 pair=watp1:1|uuid|secret|full {"psk":"JsonPskVal","token":"JsonTokVal","secret":"JsonSecVal"} Authorization: Basic dXNlcjpwYXNz`,
			},
		},
		daemonLogs: []string{
			"2026-12-30T12:00:00+0000 iran-edge-01 wattund[99]: supervising alpha-de from 198.51.100.10",
		},
		exits: []panel.Kharej{
			{
				Host:    "203.0.113.55",
				Online:  true,
				Version: "5.0.2",
				Caps:    "full",
				Link:    "alpha-de",
				Via:     []string{"alpha-de"},
				Seen:    1700002000,
				Res: &panel.Host{
					IP6:        "2001:db8:beef::42",
					CPUs:       2,
					CPUPct:     18.0,
					MemPct:     33.0,
					DiskPct:    15.0,
					Uptime:     172800,
					EngineMode: "single",
				},
				Tunnels: []panel.RemoteTunnel{
					{Name: "alpha-de", Carrier: "icmp+tls", Ports: "20030,53/udp", State: "active", Health: "ok"},
				},
				Twins: map[string]string{"alpha-de": "alpha-de"},
			},
		},
		daemon: mgr.DaemonInfo{
			Active:  true,
			PID:     99,
			Version: "5.0.2",
			Uptime:  86400,
			Running: 1,
			Tunnels: 2,
		},
	}
}

func runRPCBatch(t *testing.T, data mcpDataSource, masked bool, lines ...string) ([]rpcResponse, string) {
	t.Helper()
	var in bytes.Buffer
	for _, l := range lines {
		in.WriteString(l)
		in.WriteByte('\n')
	}
	var out, errBuf bytes.Buffer
	srv := newMCPServer(&in, &out, &errBuf, data, masked)
	if err := srv.Serve(context.Background()); err != nil {
		t.Fatalf("Serve returned error: %v", err)
	}
	var resps []rpcResponse
	for _, raw := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		var r rpcResponse
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			t.Fatalf("stdout contained non-JSON-RPC line %q: %v", raw, err)
		}
		resps = append(resps, r)
	}
	return resps, errBuf.String()
}

func extractToolText(t *testing.T, r rpcResponse) (string, bool) {
	t.Helper()
	if r.Error != nil {
		t.Fatalf("unexpected RPC error: %+v", r.Error)
	}
	b, err := json.Marshal(r.Result)
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
		IsError bool `json:"isError"`
	}
	if err := json.Unmarshal(b, &res); err != nil {
		t.Fatalf("unmarshal tool result: %v", err)
	}
	if len(res.Content) == 0 {
		t.Fatalf("empty tool content in %s", string(b))
	}
	return res.Content[0].Text, res.IsError
}

func TestMCPProtocolFramingAndErrors(t *testing.T) {
	fx := sampleMCPFixture()
	resps, _ := runRPCBatch(t, fx, true,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26","clientInfo":{"name":"test","version":"1.0"}}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		``,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":"list-1","method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"does/not/exist"}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"nonexistent"}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call"}`,
		`{not valid json`,
		`{"jsonrpc":"1.0","id":6,"method":"ping"}`,
		`{"jsonrpc":"2.0","method":"notifications/cancelled"}`,
	)

	// Expect 8 responses (2 notifications + 1 blank line produce no output).
	if len(resps) != 8 {
		t.Fatalf("got %d responses, want 8: %+v", len(resps), resps)
	}

	// 1. initialize
	if string(resps[0].ID) != "1" || resps[0].Error != nil {
		t.Fatalf("initialize failed: %+v", resps[0])
	}
	initBytes, _ := json.Marshal(resps[0].Result)
	if !strings.Contains(string(initBytes), `"protocolVersion":"2025-03-26"`) || !strings.Contains(string(initBytes), `"name":"wattun"`) {
		t.Fatalf("unexpected initialize result: %s", string(initBytes))
	}

	// 2. ping
	if string(resps[1].ID) != "2" || resps[1].Error != nil {
		t.Fatalf("ping failed: %+v", resps[1])
	}

	// 3. tools/list
	if string(resps[2].ID) != `"list-1"` || resps[2].Error != nil {
		t.Fatalf("tools/list failed: %+v", resps[2])
	}
	listBytes, _ := json.Marshal(resps[2].Result)
	var listRes struct {
		Tools []mcpToolDef `json:"tools"`
	}
	if err := json.Unmarshal(listBytes, &listRes); err != nil {
		t.Fatal(err)
	}
	if len(listRes.Tools) != 17 {
		t.Fatalf("got %d tools, want 17", len(listRes.Tools))
	}
	readOnlyTools := map[string]bool{
		"status": true, "stats": true, "doctor": true, "logs": true, "exits": true,
		"fleet": true, "traffic": true, "ports": true,
	}
	for _, td := range listRes.Tools {
		if td.Annotations == nil || td.Annotations.DestructiveHint {
			t.Errorf("tool %q must be annotated non-destructive", td.Name)
		}
		wantRO := readOnlyTools[td.Name]
		if td.Annotations.ReadOnlyHint != wantRO {
			t.Errorf("tool %q ReadOnlyHint = %v, want %v", td.Name, td.Annotations.ReadOnlyHint, wantRO)
		}
	}

	// 4. unknown method -> -32601
	if resps[3].Error == nil || resps[3].Error.Code != rpcErrMethodNotFound {
		t.Fatalf("want -32601, got %+v", resps[3])
	}
	// 5. unknown tool -> -32602
	if resps[4].Error == nil || resps[4].Error.Code != rpcErrInvalidParams {
		t.Fatalf("want -32602 for unknown tool, got %+v", resps[4])
	}
	// 6. missing params -> -32602
	if resps[5].Error == nil || resps[5].Error.Code != rpcErrInvalidParams {
		t.Fatalf("want -32602 for missing params, got %+v", resps[5])
	}
	// 7. parse error -> -32700
	if resps[6].Error == nil || resps[6].Error.Code != rpcErrParse {
		t.Fatalf("want -32700 for parse error, got %+v", resps[6])
	}
	// 8. invalid jsonrpc version -> -32600
	if resps[7].Error == nil || resps[7].Error.Code != rpcErrInvalidRequest {
		t.Fatalf("want -32600 for invalid request, got %+v", resps[7])
	}
}

func TestMCPPrivacyMaskingAndUnmasked(t *testing.T) {
	m := newMCPMasker(true)
	m.RegisterTunnels([]string{"zeta-nl", "alpha-de"})
	m.RegisterHost("iran-edge-01")
	m.RegisterHost("cdn.private.example")

	if got := m.MaskTunnel("alpha-de"); got != "tunnel-1" {
		t.Fatalf("alpha-de -> %q, want tunnel-1", got)
	}
	if got := m.MaskTunnel("zeta-nl"); got != "tunnel-2" {
		t.Fatalf("zeta-nl -> %q, want tunnel-2", got)
	}
	if got := m.ResolveTunnel("tunnel-1"); got != "alpha-de" {
		t.Fatalf("resolve tunnel-1 -> %q, want alpha-de", got)
	}

	if got := m.MaskAddr("198.51.100.42:443"); got != "198.51.x.x:443" {
		t.Fatalf("IPv4 addr -> %q", got)
	}
	if got := m.MaskAddr("[2001:db8:85a3::1]:8443"); got != "[2001:db8::xxxx]:8443" {
		t.Fatalf("IPv6 addr -> %q", got)
	}
	if got := m.MaskAddr("cdn.private.example:443"); got != "host-2:443" {
		t.Fatalf("domain addr -> %q", got)
	}

	sample := `2026-12-30T12:34:56+0000 iran-edge-01 wattun@alpha-de ver=5.0.2 host=cdn.private.example peer=198.51.100.42:443 ip6=2001:db8:85a3::8a2e:370:7334 key=Secret123 psk: MyPsk wat1:tok123 watp1:1|u|k|full {"psk":"json_psk","token":"json_tok","key":"json_key","secret":"json_sec","password":"json_pw"} Authorization: Bearer jwt_xyz Authorization: Basic dXNlcjpwYXNz`
	redacted := m.MaskText(sample)
	for _, forbidden := range []string{
		"iran-edge-01", "cdn.private.example", "alpha-de", "198.51.100.42", "8a2e",
		"Secret123", "MyPsk", "tok123", "jwt_xyz", "dXNlcjpwYXNz",
		"json_psk", "json_tok", "json_key", "json_sec", "json_pw",
	} {
		if strings.Contains(redacted, forbidden) {
			t.Errorf("masked text leaked %q:\n%s", forbidden, redacted)
		}
	}
	for _, want := range []string{
		"12:34:56", "host-1", "host-2", "tunnel-1", "5.0.2",
		"198.51.x.x:443", "2001:db8::xxxx", "wat1:[REDACTED]", "watp1:[REDACTED]",
		`"psk":"[REDACTED]"`, `"token":"[REDACTED]"`, `"password":"[REDACTED]"`,
		"Authorization: Bearer [REDACTED]", "Authorization: Basic [REDACTED]",
	} {
		if !strings.Contains(redacted, want) {
			t.Errorf("masked text missing %q:\n%s", want, redacted)
		}
	}

	// Unmasked mode leaves everything intact.
	u := newMCPMasker(false)
	if got := u.MaskTunnel("alpha-de"); got != "alpha-de" {
		t.Fatalf("unmasked tunnel -> %q", got)
	}
	if got := u.MaskAddr("198.51.100.42:443"); got != "198.51.100.42:443" {
		t.Fatalf("unmasked addr -> %q", got)
	}
	if got := u.MaskText(sample); got != sample {
		t.Fatalf("unmasked text was modified")
	}
}

func TestMCPToolsMaskedEndToEnd(t *testing.T) {
	fx := sampleMCPFixture()
	resps, _ := runRPCBatch(t, fx, true,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"status","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"stats","arguments":{"tunnel":"tunnel-1"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"doctor","arguments":{"tunnel":"tunnel-1","outage_days":500}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"logs","arguments":{"tunnel":"tunnel-1","lines":999}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"exits","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"logs","arguments":{"tunnel":"does-not-exist"}}}`,
	)

	if len(resps) != 6 {
		t.Fatalf("got %d responses, want 6", len(resps))
	}

	// Verify none of the masked tool outputs leak real tunnel names, real hostnames, real IPs, or secrets.
	forbidden := []string{
		"alpha-de", "zeta-nl", "iran-edge-01",
		"198.51.100.10", "203.0.113.55", "secret-domain.example",
		"MySuperSecretKey", "TopSecret99", "abc123.def456", "8a2e",
		"JsonPskVal", "JsonTokVal", "JsonSecVal", "dXNlcjpwYXNz",
	}
	for i := 0; i < 5; i++ {
		txt, isErr := extractToolText(t, resps[i])
		if isErr {
			t.Fatalf("tool %d unexpectedly returned isError=true: %s", i+1, txt)
		}
		for _, f := range forbidden {
			if strings.Contains(txt, f) {
				t.Errorf("tool %d leaked %q in masked mode:\n%s", i+1, f, txt)
			}
		}
	}

	// Status checks
	statusTxt, _ := extractToolText(t, resps[0])
	if !strings.Contains(statusTxt, `"tunnel-1"`) || !strings.Contains(statusTxt, `"tunnel-2"`) || !strings.Contains(statusTxt, `"198.51.x.x"`) {
		t.Errorf("unexpected status output:\n%s", statusTxt)
	}

	// Stats checks (queried by masked alias "tunnel-1" -> resolved to "alpha-de")
	statsTxt, _ := extractToolText(t, resps[1])
	if !strings.Contains(statsTxt, `"rtt_ms": 42.5`) || !strings.Contains(statsTxt, `"bond_mode": "adaptive"`) {
		t.Errorf("unexpected stats output:\n%s", statsTxt)
	}

	// Doctor checks (outage_days clamped to 90)
	doctorTxt, _ := extractToolText(t, resps[2])
	if fx.lastDaysReq != 90 {
		t.Errorf("outage_days not clamped to 90: got %d", fx.lastDaysReq)
	}
	if !strings.Contains(doctorTxt, `"duration_s": 120`) || !strings.Contains(doctorTxt, `203.0.x.x`) {
		t.Errorf("unexpected doctor output:\n%s", doctorTxt)
	}

	// Logs checks (lines clamped to 200)
	logsTxt, _ := extractToolText(t, resps[3])
	if fx.lastLogsReq != mcpMaxLogLines {
		t.Errorf("lines not clamped to %d: got %d", mcpMaxLogLines, fx.lastLogsReq)
	}
	if !strings.Contains(logsTxt, `key=[REDACTED]`) || !strings.Contains(logsTxt, `token=[REDACTED]`) || !strings.Contains(logsTxt, `wat1:[REDACTED]`) || !strings.Contains(logsTxt, `watp1:[REDACTED]`) {
		t.Errorf("logs missing secret redaction:\n%s", logsTxt)
	}

	// Exits checks
	exitsTxt, _ := extractToolText(t, resps[4])
	if !strings.Contains(exitsTxt, `"host": "203.0.x.x"`) || !strings.Contains(exitsTxt, `"2001:db8::xxxx"`) {
		t.Errorf("unexpected exits output:\n%s", exitsTxt)
	}

	// Unknown tunnel returns MCP isError=true
	errTxt, isErr := extractToolText(t, resps[5])
	if !isErr || !strings.Contains(errTxt, "tunnel not found") {
		t.Errorf("expected isError=true for unknown tunnel, got isErr=%v text=%q", isErr, errTxt)
	}
}

func TestMCPToolsUnmaskedMode(t *testing.T) {
	fx := sampleMCPFixture()
	resps, _ := runRPCBatch(t, fx, false,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"status","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"logs","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"exits","arguments":{}}}`,
	)
	if len(resps) != 3 {
		t.Fatalf("got %d responses, want 3", len(resps))
	}

	statusTxt, _ := extractToolText(t, resps[0])
	for _, want := range []string{`"masked": false`, `"alpha-de"`, `"198.51.100.10"`, `"203.0.113.55:443"`, `"iran-edge-01"`} {
		if !strings.Contains(statusTxt, want) {
			t.Errorf("unmasked status missing %q:\n%s", want, statusTxt)
		}
	}

	// Daemon logs when tunnel is omitted
	logsTxt, _ := extractToolText(t, resps[1])
	if !strings.Contains(logsTxt, `"source": "daemon"`) || !strings.Contains(logsTxt, `198.51.100.10`) {
		t.Errorf("unexpected unmasked daemon logs:\n%s", logsTxt)
	}

	exitsTxt, _ := extractToolText(t, resps[2])
	if !strings.Contains(exitsTxt, `"host": "203.0.113.55"`) || !strings.Contains(exitsTxt, `"2001:db8:beef::42"`) {
		t.Errorf("unexpected unmasked exits:\n%s", exitsTxt)
	}
}

func TestReadOutagesFileReadOnly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "outages.jsonl")
	now := time.Unix(1700500000, 0)
	oldEnd := now.AddDate(0, 0, -20).Unix()
	recentStart := now.Add(-2 * time.Hour).Unix()
	recentEnd := now.Add(-1 * time.Hour).Unix()

	content := "" +
		`{"tunnel":"old-tun","start":1690000000,"end":` + jsonInt(oldEnd) + "}\n" +
		`{"tunnel":"alpha-de","start":` + jsonInt(recentStart) + `,"end":` + jsonInt(recentEnd) + "}\n" +
		"not-json\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	got := readOutagesFile(path, 7, now)
	if len(got) != 1 || got[0].Tunnel != "alpha-de" {
		t.Fatalf("readOutagesFile got %+v, want 1 recent outage for alpha-de", got)
	}
}

func jsonInt(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestMCPBatchRequests(t *testing.T) {
	fx := sampleMCPFixture()
	var in bytes.Buffer
	// 1. Mixed batch: two requests + one notification -> array of 2 responses.
	in.WriteString(`[{"jsonrpc":"2.0","id":1,"method":"ping"},{"jsonrpc":"2.0","method":"notifications/initialized"},{"jsonrpc":"2.0","id":2,"method":"tools/list"}]` + "\n")
	// 2. Notification-only batch -> no response line at all.
	in.WriteString(`[{"jsonrpc":"2.0","method":"notifications/initialized"},{"jsonrpc":"2.0","method":"notifications/cancelled"}]` + "\n")
	// 3. Empty batch -> single -32600 error object.
	in.WriteString(`[]` + "\n")

	var out, errBuf bytes.Buffer
	srv := newMCPServer(&in, &out, &errBuf, fx, true)
	if err := srv.Serve(context.Background()); err != nil {
		t.Fatalf("Serve failed: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 output lines (mixed batch + empty batch error), got %d:\n%s", len(lines), out.String())
	}

	var batchResp []rpcResponse
	if err := json.Unmarshal([]byte(lines[0]), &batchResp); err != nil {
		t.Fatalf("first line not a JSON array: %v (%s)", err, lines[0])
	}
	if len(batchResp) != 2 || string(batchResp[0].ID) != "1" || string(batchResp[1].ID) != "2" {
		t.Fatalf("unexpected batch response: %+v", batchResp)
	}

	var emptyErr rpcResponse
	if err := json.Unmarshal([]byte(lines[1]), &emptyErr); err != nil {
		t.Fatalf("second line not a JSON object: %v (%s)", err, lines[1])
	}
	if emptyErr.Error == nil || emptyErr.Error.Code != rpcErrInvalidRequest {
		t.Fatalf("expected -32600 for empty batch, got %+v", emptyErr)
	}
}

func TestMCPServeContextCancellation(t *testing.T) {
	pr, pw := io.Pipe()
	defer pw.Close()
	defer pr.Close()

	ctx, cancel := context.WithCancel(context.Background())
	var out, errBuf bytes.Buffer
	srv := newMCPServer(pr, &out, &errBuf, sampleMCPFixture(), true)

	done := make(chan error, 1)
	go func() {
		done <- srv.Serve(ctx)
	}()

	// Cancel while stdin is blocked with no data written.
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve returned error on cancel: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Serve hung on blocked stdin after context cancellation")
	}
}

func TestMCPMaskTextCredentialsAndIPv6(t *testing.T) {
	masked, raw := newMCPMasker(true), newMCPMasker(false)
	for _, tc := range []struct{ input, want string }{
		{"wate1:abc_DEF-123", "wate1:[REDACTED]"},
		{"wat1:YWJjZA== watp1:1|u|YWI=", "wat1:[REDACTED] watp1:[REDACTED]"},
		{"123456:ABCDEFGHIJKLMNOPQRSTUVWXYZ_123", "[REDACTED]"},
		{"/bot123456789:ABCDEFGHIJKLMNOPQRSTUVWXYZ_123-/getMe", "/bot[REDACTED]/getMe"},
		{"123456:short", "123456:short"},
		{"2001:db8::", "2001:db8::xxxx"},
		{"::1", "0:0::xxxx"},
		{"::ffff:203.0.113.9", "203.0.x.x"},
		{"fe80::1%eth0", "fe80:0::xxxx"},
		{"[fe80::1%eth0]:443", "[fe80:0::xxxx]:443"},
		{"12:34:56 [::]:80", "12:34:56 [0:0::xxxx]:80"},
		{"2026-12-30T12:34:56Z", "2026-12-30T12:34:56Z"},
	} {
		if got := masked.MaskText(tc.input); got != tc.want {
			t.Errorf("MaskText(%q) = %q, want %q", tc.input, got, tc.want)
		}
		if got := raw.MaskText(tc.input); got != tc.input {
			t.Errorf("unmasked %q changed to %q", tc.input, got)
		}
	}
}

func TestMCPMaskToolErrorsAndPorts(t *testing.T) {
	fx := sampleMCPFixture()
	fx.tunnels[0].Ports = []string{"192.0.2.77:8443", "[fe80::1%eth0]:443"}
	fx.exits[0].Tunnels[0].Ports = "192.0.2.77:8443,[fe80::1%eth0]:443"
	for _, masked := range []bool{true, false} {
		resps, _ := runRPCBatch(t, fx, masked,
			`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"status"}}`,
			`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"exits"}}`,
			`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"logs","arguments":{"tunnel":"192.0.2.77 wate1:private"}}}`,
		)
		if len(resps) != 3 {
			t.Fatalf("got %d responses, want 3", len(resps))
		}
		v4, v6, entry := "192.0.2.77", "fe80::1%eth0", "wate1:private"
		if masked {
			v4, v6, entry = "192.0.x.x", "fe80:0::xxxx", "wate1:[REDACTED]"
		}
		for i, r := range resps[:2] {
			txt, isErr := extractToolText(t, r)
			if isErr || !strings.Contains(txt, v4+":8443") || !strings.Contains(txt, "["+v6+"]:443") {
				t.Errorf("masked=%v response %d unexpected ports: %s", masked, i, txt)
			}
		}
		txt, isErr := extractToolText(t, resps[2])
		if !isErr || txt != "tunnel not found: "+v4+" "+entry {
			t.Errorf("masked=%v unexpected tool error: %q, isError=%v", masked, txt, isErr)
		}
	}
}
