package panel

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMCPConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel.conf")
	if !MCPReadOnlyFile(path) {
		t.Fatal("missing config allowed control")
	}
	if err := os.WriteFile(path, []byte("port: 1234\npath: longpath\nuser: owner\npass: hash\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(path)
	if err != nil || !cfg.MCPReadOnly || !MCPReadOnlyFile(path) {
		t.Fatal("unsafe default", err)
	}
	for _, want := range []bool{false, true} {
		cfg.MCPReadOnly = want
		if err := cfg.Save(); err != nil {
			t.Fatal(err)
		}
		got, err := LoadConfig(path)
		if err != nil || got.MCPReadOnly != want || MCPReadOnlyFile(path) != want {
			t.Fatal("round trip", want, err)
		}
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("config permissions", err)
		}
	}
}

func TestMCPSettings(t *testing.T) {
	s, cfg := newTestServer(t, "")
	ck := signIn(t, s, "")
	for _, want := range []bool{true, false, true} {
		w := do(s, "PUT", api+"settings/mcp", fmt.Sprintf(`{"read_only":%t}`, want), xr, ck)
		var reply struct {
			OK       bool
			ReadOnly *bool `json:"read_only"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &reply) != nil || !reply.OK || reply.ReadOnly == nil || *reply.ReadOnly != want || MCPReadOnlyFile(cfg.file) != want {
			t.Fatal(w.Code, w.Body)
		}
		w = do(s, "GET", api+"settings", "", nil, ck)
		var settings struct {
			MCP struct {
				ReadOnly *bool `json:"read_only"`
			}
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &settings) != nil || settings.MCP.ReadOnly == nil || *settings.MCP.ReadOnly != want {
			t.Fatal(w.Code, w.Body)
		}
	}
	for _, body := range []string{`{}`, `{"read_only":null}`, `{"read_only":"false"}`} {
		if w := do(s, "PUT", api+"settings/mcp", body, xr, ck); w.Code != 400 || !s.mcpReadOnly() {
			t.Fatal(w.Code, w.Body)
		}
	}
}

func TestMCPListPeersAndRPC(t *testing.T) {
	primary, _ := newTestServer(t, "")
	if peers := MCPListPeers(primary.dataDir); peers == nil || len(peers) != 0 {
		t.Fatal(peers)
	}
	peer, _ := newTestServer(t, "")
	ts := httptest.NewUnstartedServer(peer)
	ts.TLS = &tls.Config{GetCertificate: peer.panelCertificate}
	ts.StartTLS()
	defer ts.Close()
	peer.certs.cert = &ts.TLS.Certificates[0]
	const pass = `"password":"correct horse battery"`
	w := do(peer, "POST", api+"entries/token", fmt.Sprintf(`{%s,"address":%q}`, pass, strings.TrimPrefix(ts.URL, "https://")), xr, signIn(t, peer, ""))
	var invitation struct{ Token string }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &invitation) != nil {
		t.Fatal(w.Code, w.Body)
	}
	w = do(primary, "POST", api+"entries/add", fmt.Sprintf(`{%s,"label":"north","token":%q}`, pass, invitation.Token), xr, signIn(t, primary, ""))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	peers := MCPListPeers(primary.dataDir)
	if len(peers) != 1 || peers[0].Label != "north" || peers[0].ID == "" || peers[0].URL != ts.URL {
		t.Fatal(peers)
	}
	MCPAppendAudit(peer.dataDir, "sample", "target", "ok")
	for _, q := range []string{"NORTH", peers[0].ID} {
		status, raw, matched, err := MCPRPC(context.Background(), primary.dataDir, q, "GET", "/api/audit", nil)
		var result struct{ Rows []auditRow }
		if err != nil || status != 200 || matched != peers[0] || json.Unmarshal(raw, &result) != nil || len(result.Rows) == 0 || result.Rows[0].User != "mcp" || result.Rows[0].Action != "sample" {
			t.Fatal(status, string(raw), err)
		}
	}
}
