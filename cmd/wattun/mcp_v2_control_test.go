package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/JohnWatsoon/WatTunnel/cmd/wattun/panel"
)

type auditRec struct {
	dataDir string
	action  string
	target  string
	result  string
}

type peerRPCCall struct {
	dataDir    string
	entryQuery string
	method     string
	apiPath    string
	body       any
}

type controlTestEnv struct {
	readOnly bool
	audits   []auditRec
	rpcCalls []peerRPCCall
	peers    []panel.MCPPeerEntry

	rpcStatus int
	rpcRaw    json.RawMessage
	rpcErr    error

	unitCalls    []string
	muteCalls    []string
	bondCalls    []string
	ipCalls      []string
	legCalls     []string
	portCalls    []string
	speedCalls   []string
	carrierCalls []string
	updateCalls  int
}

func setupControlTestEnv(t *testing.T) *controlTestEnv {
	t.Helper()
	env := &controlTestEnv{
		rpcStatus: 200,
		rpcRaw:    json.RawMessage(`{"ok":true}`),
	}

	origConfPath := mcpPanelConfPathFn
	origDataDir := mcpPanelDataDirFn
	origRO := mcpReadOnlyCheck
	origRPC := mcpControlPeerRPC
	origPeers := mcpControlListPeers
	origAudit := mcpAuditAppend
	origUnit := mcpLocalUnitAction
	origMute := mcpLocalCarrierMute
	origBond := mcpLocalBondMode
	origIPs := mcpLocalSetTunnelIPs
	origLeg := mcpLocalBondLeg
	origPort := mcpLocalPortManage
	origSpeed := mcpLocalSpeedtest
	origCarrier := mcpLocalChangeCarrier
	origUpdate := mcpLocalUpdate

	t.Cleanup(func() {
		mcpPanelConfPathFn = origConfPath
		mcpPanelDataDirFn = origDataDir
		mcpReadOnlyCheck = origRO
		mcpControlPeerRPC = origRPC
		mcpControlListPeers = origPeers
		mcpAuditAppend = origAudit
		mcpLocalUnitAction = origUnit
		mcpLocalCarrierMute = origMute
		mcpLocalBondMode = origBond
		mcpLocalSetTunnelIPs = origIPs
		mcpLocalBondLeg = origLeg
		mcpLocalPortManage = origPort
		mcpLocalSpeedtest = origSpeed
		mcpLocalChangeCarrier = origCarrier
		mcpLocalUpdate = origUpdate
	})

	mcpPanelConfPathFn = func() string { return "/tmp/test-panel.conf" }
	mcpPanelDataDirFn = func() string { return "/tmp/test-panel-data" }
	mcpReadOnlyCheck = func(confPath string) bool { return env.readOnly }
	mcpControlListPeers = func(dataDir string) []panel.MCPPeerEntry { return env.peers }
	mcpAuditAppend = func(dataDir, action, target, result string) {
		env.audits = append(env.audits, auditRec{
			dataDir: dataDir,
			action:  action,
			target:  target,
			result:  result,
		})
	}
	mcpControlPeerRPC = func(ctx context.Context, dataDir, entryQuery, method, apiPath string, body any) (int, json.RawMessage, panel.MCPPeerEntry, error) {
		env.rpcCalls = append(env.rpcCalls, peerRPCCall{
			dataDir:    dataDir,
			entryQuery: entryQuery,
			method:     method,
			apiPath:    apiPath,
			body:       body,
		})
		return env.rpcStatus, env.rpcRaw, panel.MCPPeerEntry{ID: entryQuery, Label: entryQuery}, env.rpcErr
	}
	mcpLocalUnitAction = func(tunnel, action string) error {
		env.unitCalls = append(env.unitCalls, tunnel+":"+action)
		return nil
	}
	mcpLocalCarrierMute = func(ctx context.Context, tunnel, path string, mute bool) error {
		env.muteCalls = append(env.muteCalls, tunnel+":"+path+":"+boolStr(mute))
		return nil
	}
	mcpLocalBondMode = func(ctx context.Context, tunnel, mode string) error {
		env.bondCalls = append(env.bondCalls, tunnel+":"+mode)
		return nil
	}
	mcpLocalSetTunnelIPs = func(tunnel string, upd mcpTunnelIPUpdate) error {
		env.ipCalls = append(env.ipCalls, tunnel+":"+upd.Bind+":"+upd.SrcIP)
		return nil
	}
	mcpLocalBondLeg = func(ctx context.Context, tunnel, op, carrier string) error {
		env.legCalls = append(env.legCalls, tunnel+":"+op+":"+carrier)
		return nil
	}
	mcpLocalPortManage = func(tunnel string, req mcpPortManageReq) error {
		env.portCalls = append(env.portCalls, tunnel+":"+req.Op+":"+req.Port+":"+strings.Join(req.Ports, ","))
		return nil
	}
	mcpLocalSpeedtest = func(tunnel string) (panel.Speed, panel.Speed, error) {
		env.speedCalls = append(env.speedCalls, tunnel)
		return panel.Speed{Dir: "down", OK: true, MBps: 42.5, Seconds: 0.24},
			panel.Speed{Dir: "up", OK: true, MBps: 31.0, Seconds: 0.32}, nil
	}
	mcpLocalChangeCarrier = func(tunnel, carrier string) ([]string, error) {
		env.carrierCalls = append(env.carrierCalls, tunnel+":"+carrier)
		return []string{"switched to " + carrier}, nil
	}
	mcpLocalUpdate = func(ctx context.Context) error {
		env.updateCalls++
		return nil
	}

	return env
}

func boolStr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

func newTestControlServer(masked bool) *mcpServer {
	return newMCPServer(strings.NewReader(""), io.Discard, io.Discard, sampleMCPFixture(), masked)
}

func TestMCPControlReadOnlyGate(t *testing.T) {
	env := setupControlTestEnv(t)
	srv := newTestControlServer(true)

	// 1. Config is read-only (true) -> blocked
	env.readOnly = true
	_, handled, err := srv.dispatchControlTool(context.Background(), "tunnel_action", map[string]any{
		"tunnel": "tunnel-1",
		"action": "restart",
	}, false)
	if !handled {
		t.Fatal("expected handled=true")
	}
	if err == nil || err.Error() != mcpReadOnlyErrMsg {
		t.Fatalf("expected read-only error %q, got %v", mcpReadOnlyErrMsg, err)
	}
	if len(env.unitCalls) != 0 {
		t.Fatalf("local unit action must not run when read-only; got %v", env.unitCalls)
	}
	if len(env.audits) != 1 || env.audits[0].action != "mcp:tunnel_action" || env.audits[0].result != mcpReadOnlyErrMsg {
		t.Fatalf("expected audit log on read-only rejection, got %+v", env.audits)
	}

	// 2. Config is writable (false), forceReadOnly=false -> allowed (and masked alias resolved!)
	env.readOnly = false
	res, handled, err := srv.dispatchControlTool(context.Background(), "tunnel_action", map[string]any{
		"tunnel": "tunnel-1",
		"action": "restart",
	}, false)
	if !handled || err != nil {
		t.Fatalf("expected allowed execution, got handled=%v err=%v", handled, err)
	}
	if len(env.unitCalls) != 1 || env.unitCalls[0] != "alpha-de:restart" {
		t.Fatalf("expected resolved tunnel alpha-de:restart, got %v", env.unitCalls)
	}
	if m, ok := res.(map[string]any); !ok || m["tunnel"] != "tunnel-1" {
		t.Fatalf("expected masked tunnel-1 in result, got %#v", res)
	}

	// 3. Config is writable (false), but forceReadOnly=true -> blocked
	env.readOnly = false
	_, handled, err = srv.dispatchControlTool(context.Background(), "tunnel_action", map[string]any{
		"tunnel": "tunnel-1",
		"action": "restart",
	}, true)
	if !handled || err == nil || err.Error() != mcpReadOnlyErrMsg {
		t.Fatalf("expected forceReadOnly block, got handled=%v err=%v", handled, err)
	}
	if len(env.unitCalls) != 1 {
		t.Fatalf("local unit action must not run when forceReadOnly=true; got %v", env.unitCalls)
	}
	if len(env.audits) != 3 {
		t.Fatalf("expected 3 audit entries total, got %d", len(env.audits))
	}
}

func TestMCPControlUnknownToolNotHandled(t *testing.T) {
	env := setupControlTestEnv(t)
	srv := newTestControlServer(true)

	_, handled, err := srv.dispatchControlTool(context.Background(), "status", nil, true)
	if handled || err != nil {
		t.Fatalf("expected handled=false err=nil for non-control tool, got handled=%v err=%v", handled, err)
	}
	if len(env.audits) != 0 {
		t.Fatalf("non-control tool should not write control audit, got %+v", env.audits)
	}
}

func TestMCPControlValidationAndAudit(t *testing.T) {
	env := setupControlTestEnv(t)
	srv := newTestControlServer(true)

	cases := []struct {
		name    string
		tool    string
		args    map[string]any
		wantErr string
	}{
		{
			name:    "tunnel_action missing tunnel",
			tool:    "tunnel_action",
			args:    map[string]any{"action": "start"},
			wantErr: "missing required parameter: tunnel",
		},
		{
			name:    "tunnel_action invalid action",
			tool:    "tunnel_action",
			args:    map[string]any{"tunnel": "tunnel-1", "action": "destroy"},
			wantErr: "invalid action",
		},
		{
			name:    "carrier_mute missing mute bool",
			tool:    "carrier_mute",
			args:    map[string]any{"tunnel": "tunnel-1", "path": "tls"},
			wantErr: "missing required boolean parameter: mute",
		},
		{
			name:    "carrier_mute invalid path",
			tool:    "carrier_mute",
			args:    map[string]any{"tunnel": "tunnel-1", "path": "bad\npath", "mute": true},
			wantErr: "invalid carrier path",
		},
		{
			name:    "bond_mode invalid mode",
			tool:    "bond_mode",
			args:    map[string]any{"tunnel": "tunnel-1", "mode": "turbo"},
			wantErr: "invalid bond mode",
		},
		{
			name:    "set_tunnel_ips no fields",
			tool:    "set_tunnel_ips",
			args:    map[string]any{"tunnel": "tunnel-1"},
			wantErr: "at least one IP setting",
		},
		{
			name:    "set_tunnel_ips invalid src_ip",
			tool:    "set_tunnel_ips",
			args:    map[string]any{"tunnel": "tunnel-1", "src_ip": "not-an-ip"},
			wantErr: "invalid src_ip",
		},
		{
			name:    "set_tunnel_ips invalid pool mode",
			tool:    "set_tunnel_ips",
			args:    map[string]any{"tunnel": "tunnel-1", "src_pool_mode": "random"},
			wantErr: "invalid src_pool_mode",
		},
		{
			name:    "bond_leg invalid op",
			tool:    "bond_leg",
			args:    map[string]any{"tunnel": "tunnel-1", "op": "toggle", "carrier": "tls"},
			wantErr: "invalid op",
		},
		{
			name:    "bond_leg invalid carrier",
			tool:    "bond_leg",
			args:    map[string]any{"tunnel": "tunnel-1", "op": "add", "carrier": "udp"},
			wantErr: "invalid carrier",
		},
		{
			name:    "port_manage missing ports on add",
			tool:    "port_manage",
			args:    map[string]any{"tunnel": "tunnel-1", "op": "add"},
			wantErr: "ports is required",
		},
		{
			name:    "port_manage invalid port on limit",
			tool:    "port_manage",
			args:    map[string]any{"tunnel": "tunnel-1", "op": "limit", "port": "99999"},
			wantErr: "invalid port",
		},
		{
			name:    "port_manage invalid period on limit",
			tool:    "port_manage",
			args:    map[string]any{"tunnel": "tunnel-1", "op": "limit", "port": "443", "period": "year"},
			wantErr: "invalid period",
		},
		{
			name:    "port_manage invalid port on reset_quota",
			tool:    "port_manage",
			args:    map[string]any{"tunnel": "tunnel-1", "op": "reset_quota", "port": "abc"},
			wantErr: "invalid port",
		},
		{
			name:    "speedtest missing tunnel",
			tool:    "speedtest",
			args:    map[string]any{},
			wantErr: "missing required parameter: tunnel",
		},
		{
			name:    "change_carrier invalid carrier",
			tool:    "change_carrier",
			args:    map[string]any{"tunnel": "tunnel-1", "carrier": "bogus-proto"},
			wantErr: "invalid carrier",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			beforeAudits := len(env.audits)
			_, handled, err := srv.dispatchControlTool(context.Background(), tc.tool, tc.args, false)
			if !handled {
				t.Fatalf("expected handled=true")
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("expected error containing %q, got %v", tc.wantErr, err)
			}
			if len(env.audits) != beforeAudits+1 {
				t.Fatalf("expected 1 new audit record, got %d", len(env.audits)-beforeAudits)
			}
			last := env.audits[len(env.audits)-1]
			if last.action != "mcp:"+tc.tool || last.result == "ok" {
				t.Fatalf("unexpected audit record: %+v", last)
			}
		})
	}
}

func TestMCPControlLocalAllTools(t *testing.T) {
	env := setupControlTestEnv(t)
	srv := newTestControlServer(true)

	calls := []struct {
		tool string
		args map[string]any
	}{
		{"tunnel_action", map[string]any{"tunnel": "tunnel-1", "action": "start"}},
		{"carrier_mute", map[string]any{"tunnel": "tunnel-1", "path": "tls", "mute": true}},
		{"bond_mode", map[string]any{"tunnel": "tunnel-1", "mode": "adaptive"}},
		{"set_tunnel_ips", map[string]any{"tunnel": "tunnel-1", "bind": "198.51.100.10", "src_ip": "198.51.100.10", "src_pool_spread": true}},
		{"bond_leg", map[string]any{"tunnel": "tunnel-1", "op": "add", "carrier": "wss"}},
		{"port_manage", map[string]any{"tunnel": "tunnel-1", "op": "add", "ports": []any{"8443:443"}}},
		{"port_manage", map[string]any{"tunnel": "tunnel-1", "op": "limit", "port": "443", "rate": "10mbit", "quota": "50G", "period": "month"}},
		{"port_manage", map[string]any{"tunnel": "tunnel-1", "op": "reset_quota", "port": "443"}},
		{"speedtest", map[string]any{"tunnel": "tunnel-1"}},
		{"change_carrier", map[string]any{"tunnel": "tunnel-1", "carrier": "grpc"}},
		{"update_fleet", map[string]any{"target": "local"}},
	}

	for _, c := range calls {
		res, handled, err := srv.dispatchControlTool(context.Background(), c.tool, c.args, false)
		if !handled || err != nil {
			t.Fatalf("tool %s failed: handled=%v err=%v", c.tool, handled, err)
		}
		if res == nil {
			t.Fatalf("tool %s returned nil result", c.tool)
		}
	}

	if len(env.unitCalls) != 1 || env.unitCalls[0] != "alpha-de:start" {
		t.Fatalf("unexpected unitCalls: %v", env.unitCalls)
	}
	if len(env.muteCalls) != 1 || env.muteCalls[0] != "alpha-de:tls:true" {
		t.Fatalf("unexpected muteCalls: %v", env.muteCalls)
	}
	if len(env.bondCalls) != 1 || env.bondCalls[0] != "alpha-de:adaptive" {
		t.Fatalf("unexpected bondCalls: %v", env.bondCalls)
	}
	if len(env.ipCalls) != 1 || env.ipCalls[0] != "alpha-de:198.51.100.10:198.51.100.10" {
		t.Fatalf("unexpected ipCalls: %v", env.ipCalls)
	}
	if len(env.legCalls) != 1 || env.legCalls[0] != "alpha-de:add:wss" {
		t.Fatalf("unexpected legCalls: %v", env.legCalls)
	}
	if len(env.portCalls) != 3 {
		t.Fatalf("unexpected portCalls: %v", env.portCalls)
	}
	if len(env.speedCalls) != 1 || env.speedCalls[0] != "alpha-de" {
		t.Fatalf("unexpected speedCalls: %v", env.speedCalls)
	}
	if len(env.carrierCalls) != 1 || env.carrierCalls[0] != "alpha-de:grpc" {
		t.Fatalf("unexpected carrierCalls: %v", env.carrierCalls)
	}
	if env.updateCalls != 1 {
		t.Fatalf("expected 1 local update call, got %d", env.updateCalls)
	}
	if len(env.audits) != len(calls) {
		t.Fatalf("expected %d audit entries, got %d", len(calls), len(env.audits))
	}
	for i, a := range env.audits {
		if a.result != "ok" {
			t.Fatalf("audit[%d] expected ok, got %+v", i, a)
		}
	}
}

func TestMCPControlPeerForwardingAll9Tools(t *testing.T) {
	env := setupControlTestEnv(t)
	env.peers = []panel.MCPPeerEntry{
		{ID: "peer-1", Label: "iran-2", URL: "https://peer-1"},
	}
	srv := newTestControlServer(true)

	cases := []struct {
		name       string
		tool       string
		args       map[string]any
		wantEntry  string
		wantMethod string
		wantPath   string
	}{
		{
			name:       "tunnel_action",
			tool:       "tunnel_action",
			args:       map[string]any{"tunnel": "tunA", "action": "restart", "entry": "iran-2"},
			wantEntry:  "iran-2",
			wantMethod: "POST",
			wantPath:   "tunnels/tunA/restart",
		},
		{
			name:       "carrier_mute",
			tool:       "carrier_mute",
			args:       map[string]any{"tunnel": "tunA", "path": "udp", "mute": true, "entry": "iran-2"},
			wantEntry:  "iran-2",
			wantMethod: "POST",
			wantPath:   "tunnels/tunA/mute",
		},
		{
			name:       "bond_mode",
			tool:       "bond_mode",
			args:       map[string]any{"tunnel": "tunA", "mode": "balanced", "entry": "iran-2"},
			wantEntry:  "iran-2",
			wantMethod: "POST",
			wantPath:   "tunnels/tunA/bond-mode",
		},
		{
			name:       "set_tunnel_ips",
			tool:       "set_tunnel_ips",
			args:       map[string]any{"tunnel": "tunA", "src_ip": "198.51.100.20", "entry": "iran-2"},
			wantEntry:  "iran-2",
			wantMethod: "PUT",
			wantPath:   "tunnels/tunA/settings",
		},
		{
			name:       "bond_leg",
			tool:       "bond_leg",
			args:       map[string]any{"tunnel": "tunA", "op": "add", "carrier": "tls", "entry": "iran-2"},
			wantEntry:  "iran-2",
			wantMethod: "POST",
			wantPath:   "tunnels/tunA/tool",
		},
		{
			name:       "port_manage add",
			tool:       "port_manage",
			args:       map[string]any{"tunnel": "tunA", "op": "add", "ports": []any{"443"}, "entry": "iran-2"},
			wantEntry:  "iran-2",
			wantMethod: "PUT",
			wantPath:   "tunnels/tunA/ports",
		},
		{
			name:       "port_manage limit",
			tool:       "port_manage",
			args:       map[string]any{"tunnel": "tunA", "op": "limit", "port": "443", "rate": "5mbit", "entry": "iran-2"},
			wantEntry:  "iran-2",
			wantMethod: "PUT",
			wantPath:   "tunnels/tunA/limit",
		},
		{
			name:       "port_manage reset_quota",
			tool:       "port_manage",
			args:       map[string]any{"tunnel": "tunA", "op": "reset_quota", "port": "443", "entry": "iran-2"},
			wantEntry:  "iran-2",
			wantMethod: "POST",
			wantPath:   "tunnels/tunA/quota-reset",
		},
		{
			name:       "speedtest",
			tool:       "speedtest",
			args:       map[string]any{"tunnel": "tunA", "entry": "iran-2"},
			wantEntry:  "iran-2",
			wantMethod: "POST",
			wantPath:   "tunnels/tunA/speedtest",
		},
		{
			name:       "change_carrier",
			tool:       "change_carrier",
			args:       map[string]any{"tunnel": "tunA", "carrier": "wss", "entry": "iran-2"},
			wantEntry:  "iran-2",
			wantMethod: "POST",
			wantPath:   "tunnels/tunA/carrier",
		},
		{
			name:       "update_fleet peer",
			tool:       "update_fleet",
			args:       map[string]any{"target": "iran-2"},
			wantEntry:  "iran-2",
			wantMethod: "POST",
			wantPath:   "update",
		},
		{
			name:       "update_fleet all",
			tool:       "update_fleet",
			args:       map[string]any{},
			wantEntry:  "peer-1",
			wantMethod: "POST",
			wantPath:   "update",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env.rpcCalls = nil
			res, handled, err := srv.dispatchControlTool(context.Background(), tc.tool, tc.args, false)
			if !handled || err != nil {
				t.Fatalf("expected success, got handled=%v err=%v", handled, err)
			}
			if res == nil {
				t.Fatal("expected non-nil result")
			}
			if len(env.rpcCalls) != 1 {
				t.Fatalf("expected 1 peer RPC call, got %d", len(env.rpcCalls))
			}
			got := env.rpcCalls[0]
			if got.entryQuery != tc.wantEntry || got.method != tc.wantMethod || got.apiPath != tc.wantPath {
				t.Fatalf("RPC mismatch: got (%s %s %s), want (%s %s %s)",
					got.entryQuery, got.method, got.apiPath,
					tc.wantEntry, tc.wantMethod, tc.wantPath)
			}
		})
	}
}

func TestMCPControlSecretSanitization(t *testing.T) {
	env := setupControlTestEnv(t)
	env.rpcRaw = json.RawMessage(`{"ok":true,"token":"wat1:supersecret","note":"leak watp1:abc123"}`)
	srv := newTestControlServer(false) // even when unmasked, secrets must be redacted

	res, handled, err := srv.dispatchControlTool(context.Background(), "tunnel_action", map[string]any{
		"tunnel": "tunA",
		"action": "restart",
		"entry":  "iran-2",
	}, false)
	if !handled || err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	b, _ := json.Marshal(res)
	s := string(b)
	if strings.Contains(s, "supersecret") || strings.Contains(s, "abc123") {
		t.Fatalf("secret leaked in control response: %s", s)
	}
}

func TestMCPControlPeerRPCErrorPropagatedAndAudited(t *testing.T) {
	env := setupControlTestEnv(t)
	env.rpcErr = errors.New("connection refused")
	srv := newTestControlServer(true)

	_, handled, err := srv.dispatchControlTool(context.Background(), "speedtest", map[string]any{
		"tunnel": "tunA",
		"entry":  "iran-2",
	}, false)
	if !handled || err == nil || !strings.Contains(err.Error(), "connection refused") {
		t.Fatalf("expected peer RPC error, got handled=%v err=%v", handled, err)
	}
	if len(env.audits) != 1 || !strings.Contains(env.audits[0].result, "connection refused") {
		t.Fatalf("expected failure audited, got %+v", env.audits)
	}
}

func TestMCPControlToolDefsSchemas(t *testing.T) {
	defs := mcpControlToolDefs()
	wantNames := map[string]bool{
		"tunnel_action":  true,
		"carrier_mute":   true,
		"bond_mode":      true,
		"set_tunnel_ips": true,
		"bond_leg":       true,
		"port_manage":    true,
		"speedtest":      true,
		"change_carrier": true,
		"update_fleet":   true,
	}
	if len(defs) != len(wantNames) {
		t.Fatalf("expected %d control tools, got %d", len(wantNames), len(defs))
	}
	seen := map[string]bool{}
	for _, d := range defs {
		if !wantNames[d.Name] {
			t.Errorf("unexpected tool name: %q", d.Name)
		}
		if seen[d.Name] {
			t.Errorf("duplicate tool name: %q", d.Name)
		}
		seen[d.Name] = true
		if d.Description == "" {
			t.Errorf("tool %q has empty description", d.Name)
		}
		if d.Annotations == nil {
			t.Errorf("tool %q missing annotations", d.Name)
			continue
		}
		if d.Annotations.ReadOnlyHint {
			t.Errorf("control tool %q must have readOnlyHint=false", d.Name)
		}
		if d.Annotations.DestructiveHint {
			t.Errorf("control tool %q must have destructiveHint=false", d.Name)
		}
		if d.Annotations.OpenWorldHint {
			t.Errorf("control tool %q must have openWorldHint=false", d.Name)
		}
		if d.InputSchema["type"] != "object" {
			t.Errorf("tool %q schema type must be object", d.Name)
		}
		if ap, ok := d.InputSchema["additionalProperties"].(bool); !ok || ap {
			t.Errorf("tool %q schema must set additionalProperties=false", d.Name)
		}
		props, ok := d.InputSchema["properties"].(map[string]any)
		if !ok || len(props) == 0 {
			t.Errorf("tool %q schema must define properties", d.Name)
		}
		if d.Name != "update_fleet" {
			if _, hasEntry := props["entry"]; !hasEntry {
				t.Errorf("tunnel-scoped tool %q must define optional entry property", d.Name)
			}
		}
	}
}

func TestMCPPeerIPSettings(t *testing.T) {
	env := setupControlTestEnv(t)
	env.peers = []panel.MCPPeerEntry{{ID: "peer-1", Label: "iran-2", URL: "https://peer-1"}}
	s := newTestControlServer(true)
	args := map[string]any{"entry": "iran-2", "tunnel": "tunA", "peer_ip": "2001:0db8::1", "peer_pool": []any{"192.0.2.5", "[::1]:8443"}, "peer_pool_mode": "adaptive"}
	for _, want := range []string{"192.0.2.5,[::1]:8443", ""} {
		if _, _, err := s.ctrlSetTunnelIPs(t.Context(), args); err != nil {
			t.Fatal(err)
		}
		set := env.rpcCalls[len(env.rpcCalls)-1].body.(map[string]any)["set"].(map[string]string)
		if pool, ok := set["peer-pool"]; !ok || pool != want || set["peer-ip"] != "2001:db8::1" || set["peer-pool-mode"] != "adaptive" {
			t.Fatal(set)
		}
		args["peer_pool"] = []any{}
	}
	for k, v := range map[string]any{"peer_ip": "bad", "peer_pool": []any{3}, "peer_pool_mode": "random"} {
		if _, err := parseTunnelIPUpdate(map[string]any{k: v}); err == nil {
			t.Error(k)
		}
	}
	for k, v := range map[string]any{"ips": []string{"192.0.2.5"}, "peer_ip": "192.0.2.5", "peer_pool": []any{"192.0.2.5:443"}} {
		raw, err := json.Marshal(s.redactRead(k, v))
		if err != nil || !strings.Contains(string(raw), "192.0.x.x") {
			t.Error(k, string(raw), err)
		}
	}
}
