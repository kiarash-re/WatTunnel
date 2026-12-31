package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JohnWatsoon/WatTunnel/cmd/wattun/mgr"
	"github.com/JohnWatsoon/WatTunnel/cmd/wattun/panel"
)

func mcpReadFixture(t *testing.T, masked bool) *mcpServer {
	dir := t.TempDir()
	list, rpc, data, conf, cfg, ip, metrics := mcpListPeers, mcpPeerRPC, mcpPanelDataDir, mcpPanelConfPath, mcpReadCfg, mcpReadActiveIP, mcpReadMetrics
	t.Cleanup(func() {
		mcpListPeers, mcpPeerRPC, mcpPanelDataDir, mcpPanelConfPath, mcpReadCfg, mcpReadActiveIP, mcpReadMetrics = list, rpc, data, conf, cfg, ip, metrics
	})
	mcpPanelDataDir = func() string { return dir }
	mcpPanelConfPath = func() string { return filepath.Join(dir, "panel.conf") }
	peers := []panel.MCPPeerEntry{{ID: "a", Label: "east.example"}, {ID: "b", Label: "west.example"}}
	mcpListPeers = func(string) []panel.MCPPeerEntry { return peers }
	mcpPeerRPC = func(ctx context.Context, d, q, method, path string, body any) (int, json.RawMessage, panel.MCPPeerEntry, error) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 6*time.Second || d != dir || method != "GET" || body != nil {
			t.Error("wrong RPC parameters")
		}
		if q == "b" {
			return 0, nil, peers[1], errors.New("west.example unavailable")
		}
		if q != "a" && q != "east.example" {
			t.Errorf("unexpected peer %q", q)
		}
		var raw string
		switch path {
		case "overview":
			raw = `{"host":{"name":"private.example","ip":"192.0.2.2","version":"2"},"tunnels":[{"name":"hidden","active":true}],"kharej":[{"host":"exit.example"}]}`
		case "traffic?days=7":
			h := time.Now().Truncate(time.Hour)
			raw = fmt.Sprintf(`{"days":[{"day":%q,"tunnels":{"hidden":[20,2]}}],"hours":[{"t":%d,"d":20,"u":2}]}`, h.Format(time.DateOnly), h.Unix())
		case "tunnels/hidden/ports":
			raw = `{"ports":[{"port":"443","down":9}],"host":"private.example","note":"via proxy.example 192.0.2.2"}`
		default:
			t.Errorf("unexpected path %s", path)
		}
		return 200, json.RawMessage(raw), peers[0], nil
	}
	return &mcpServer{mask: newMCPMasker(masked), data: &fakeMCPData{host: panel.Host{Name: "primary.example", IP: "192.0.2.1"}, tunnels: []panel.Tunnel{{Name: "hidden", Active: true}}, exits: []panel.Kharej{{Host: "exit.example"}}}}
}

func mcpReadPrivate(t *testing.T, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{".example", "192.0.2.", "hidden"} {
		if strings.Contains(string(b), secret) {
			t.Fatalf("privacy leak %s", b)
		}
	}
}

func TestMCPV2ReadFleet(t *testing.T) {
	s := mcpReadFixture(t, true)
	v, err := s.toolFleet(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	mcpReadPrivate(t, v)
	m := v.(map[string]any)
	entries := m["entries"].([]map[string]any)
	exits := m["exits"].([]map[string]any)
	if len(entries) != 3 || entries[0]["online"] != true || entries[1]["version"] != "2" || entries[1]["active"] != 1 || entries[2]["online"] != false || len(exits) != 1 || len(exits[0]["entries"].([]string)) != 2 {
		t.Fatal(v)
	}
}

func TestMCPV2ReadTraffic(t *testing.T) {
	s := mcpReadFixture(t, false)
	h := time.Now().Truncate(time.Hour).Unix()
	path := filepath.Join(mcpPanelDataDir(), "traffic.jsonl")
	if err := os.WriteFile(path, []byte(fmt.Sprintf(`{"t":%d,"n":"hidden","d":10,"u":1}`, h)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".cur", []byte(fmt.Sprintf(`{"Hour":%d,"Cur":{"second":[5,1]}}`, h)), 0600); err != nil {
		t.Fatal(err)
	}
	for entry, want := range map[string]float64{"": 15, "east.example": 20, "all": 35} {
		v, err := s.toolTraffic(t.Context(), "", entry, 0)
		if err != nil {
			t.Fatal(err)
		}
		m := v.(map[string]any)
		for _, key := range []string{"daily", "hourly"} {
			rows := m[key].([]map[string]any)
			if len(rows) != 1 || rows[0]["down"] != want {
				t.Fatal(v)
			}
		}
		if entry == "all" && (len(m["tunnels"].([]map[string]any)) != 3 || len(m["offline"].([]string)) != 1) {
			t.Fatal(v)
		}
	}
	s.mask = newMCPMasker(true)
	v, err := s.toolTraffic(t.Context(), "tunnel-1", "all", 7)
	if err != nil {
		t.Fatal(err)
	}
	mcpReadPrivate(t, v)
	if v.(map[string]any)["daily"].([]map[string]any)[0]["down"] != float64(30) {
		t.Fatal(v)
	}
	for _, days := range []any{0, 91, 1.5, "7"} {
		if _, ok, err := s.dispatchReadV2Tool(t.Context(), "traffic", map[string]any{"days": days}); !ok || err == nil {
			t.Fatal(days)
		}
	}
}

func TestMCPV2ReadPorts(t *testing.T) {
	s := mcpReadFixture(t, true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ports" || r.Method != "GET" {
			t.Error(r.URL)
		}
		fmt.Fprint(w, `{"443":{"bytes_down_total":42,"conns_active":3,"rate_bps_up":4,"quota_exceeded":true,"quota_period":"month"}}`)
	}))
	defer srv.Close()
	mcpReadMetrics = func(n string) []string {
		if n != "hidden" {
			t.Fatal(n)
		}
		return []string{strings.TrimPrefix(srv.URL, "http://")}
	}
	v, err := s.toolPorts(t.Context(), "tunnel-1", "")
	if err != nil {
		t.Fatal(err)
	}
	row := v.(map[string]any)["ports"].([]map[string]any)[0]
	if row["down"] != int64(42) || row["rate_up"] != int64(4) || row["conns"] != int64(3) || row["exceeded"] != true || row["period"] != "month" {
		t.Fatal(v)
	}
	v, err = s.toolPorts(t.Context(), "hidden", "a")
	if err != nil {
		t.Fatal(err)
	}
	mcpReadPrivate(t, v)
	if v.(map[string]any)["entry"].(map[string]any)["id"] != "a" {
		t.Fatal(v)
	}
}

func TestMCPV2ReadEnrich(t *testing.T) {
	for _, masked := range []bool{false, true} {
		s := mcpReadFixture(t, masked)
		if err := os.WriteFile(mcpPanelConfPath(), []byte("port: 443\npath: longpath\nuser: test\npass: test\nip-roles: 192.0.2.1=user,192.0.2.2=tunnel\n"), 0600); err != nil {
			t.Fatal(err)
		}
		mcpReadCfg = func(n, k string) string {
			return map[string]string{"bind": "192.0.2.1", "src-pool": "192.0.2.1,192.0.2.2", "src-pool-mode": "balanced"}[k]
		}
		mcpReadActiveIP = func(string) string { return "192.0.2.2" }
		base := s.enrichStatusPayload(map[string]any{"host": map[string]any{}, "tunnels": []map[string]any{{}}}, s.seedTunnels())
		row := base["tunnels"].([]map[string]any)[0]
		ip, paths := s.enrichPathStats("hidden", []mgr.PathInfo{{SrcIP: "192.0.2.2", Alive: true}})
		if len(base["host"].(map[string]any)["ip_roles"].(map[string]string)) != 2 || row["src_pool_spread"] != true || row["active_local_ip"] != ip || paths[0]["src_ip"] != ip || ip != s.mask.MaskAddr("192.0.2.2") {
			t.Fatal(base, paths)
		}
		if masked {
			mcpReadPrivate(t, base)
			mcpReadPrivate(t, paths)
		}
	}
}
