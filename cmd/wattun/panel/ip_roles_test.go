package panel

import (
	"encoding/json"
	"maps"
	"slices"
	"testing"
)

func TestNormalizeRoles(t *testing.T) {
	roles, ok := normalizeRoles(map[string]string{
		"2001:0db8:0::1": "tunnel", "::ffff:192.0.2.1": "user", "192.0.2.2": "both",
	})
	if !ok || !maps.Equal(roles, map[string]string{"2001:db8::1": "tunnel", "192.0.2.1": "user"}) {
		t.Fatalf("normalized roles: %v, %v", roles, ok)
	}
	if got := formatRoles(roles); got != "192.0.2.1=user,2001:db8::1=tunnel" {
		t.Fatalf("serialized roles: %q", got)
	}
	for _, bad := range []map[string]string{
		{"example.org": "user"}, {"192.0.2.1": "unknown"},
		{"192.0.2.1": "both", "::ffff:192.0.2.1": "tunnel"},
		{"2001:db8::1": "user", "2001:db8:0::1": "user"},
	} {
		if _, ok := normalizeRoles(bad); ok {
			t.Errorf("accepted invalid roles: %v", bad)
		}
	}
}

type ipRoleBackend struct{ fakeBE }

func (ipRoleBackend) LocalIPs() []LocalIP {
	return []LocalIP{{IP: "192.0.2.1"}, {IP: "2001:db8::1"}, {IP: "192.0.2.2"}}
}

func TestDefaultBind(t *testing.T) {
	s := &Server{cfg: &Config{}, be: ipRoleBackend{}}
	for _, tc := range []struct {
		roles map[string]string
		want  string
	}{
		{nil, ""},
		{map[string]string{"192.0.2.1": "user"}, ""},
		{map[string]string{"192.0.2.1": "tunnel", "192.0.2.2": "user"}, "2001:db8::1,192.0.2.2"},
		{map[string]string{"192.0.2.1": "tunnel", "2001:db8::1": "tunnel"}, "192.0.2.2"},
	} {
		s.cfg.IPRoles = tc.roles
		if got := s.defaultBind(); got != tc.want {
			t.Errorf("roles %v: got %q, want %q", tc.roles, got, tc.want)
		}
	}
}

func TestTunnelIPConfigNormalize(t *testing.T) {
	for _, mode := range []string{"", "adaptive", "balanced", "active-backup"} {
		v := TunnelIPConfig{
			Bind:        " 192.0.2.1,2001:0db8::1,::ffff:192.0.2.1 ",
			SrcPool:     []string{" 2001:0db8::2 ", "192.0.2.2", "2001:db8::2"},
			SrcPoolMode: mode, PeerV4: "192.0.2.3:443", PeerV6: "[2001:0db8::3]:65535",
		}
		if err := v.Normalize(); err != nil {
			t.Fatal(err)
		}
		if v.Bind != "192.0.2.1,2001:db8::1" || !slices.Equal(v.SrcPool, []string{"2001:db8::2", "192.0.2.2"}) ||
			v.SrcPoolMode != mode || v.PeerV4 != "192.0.2.3:443" || v.PeerV6 != "[2001:db8::3]:65535" {
			t.Errorf("unexpected config: %+v", v)
		}
	}
	v := TunnelIPConfig{PeerV4: "edge.example.org:443", PeerV6: "2001:db8::2"}
	if err := v.Normalize(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []TunnelIPConfig{
		{Bind: "192.0.2.1,"}, {SrcPool: []string{"bad"}}, {SrcPoolMode: "random"},
		{SrcPoolSpread: "yes"}, {SrcPoolSpread: "invalid"},
		{PeerV4: "2001:db8::2"}, {PeerV6: "192.0.2.1"}, {PeerV4: "192.0.2.1:0"},
		{PeerV6: "[2001:db8::1]:65536"}, {PeerV4: "host:80"}, {PeerV4: "edge.example.org"},
	} {
		if err := bad.Normalize(); err == nil {
			t.Errorf("accepted invalid settings: %+v", bad)
		}
	}
	for _, tc := range []struct {
		in, want string
		empty    bool
	}{
		{"", "", true},
		{"true", "", true},
		{"false", "false", false},
	} {
		v := TunnelIPConfig{SrcPoolSpread: tc.in}
		if err := v.Normalize(); err != nil {
			t.Fatalf("SrcPoolSpread %q: %v", tc.in, err)
		}
		if v.SrcPoolSpread != tc.want || v.empty() != tc.empty {
			t.Errorf("SrcPoolSpread %q: got %q (empty=%v), want %q (empty=%v)", tc.in, v.SrcPoolSpread, v.empty(), tc.want, tc.empty)
		}
	}
}

func TestTunnelSettingsSrcPoolSpread(t *testing.T) {
	s, _ := newTestServer(t, "")
	ck := signIn(t, s, "")
	defer RegisterTunnelIPConfig(readTunnelIPs, saveTunnelIPs)

	stored := TunnelIPConfig{SrcPool: []string{"2001:db8::1", "192.0.2.1"}}
	saves := 0
	RegisterTunnelIPConfig(
		func(string) TunnelIPConfig { return stored },
		func(_ string, v TunnelIPConfig) error {
			saves++
			stored = v
			return nil
		},
	)

	w := do(s, "GET", api+"tunnels/t1/settings", "", nil, ck)
	if w.Code != 200 {
		t.Fatalf("GET settings: %d %s", w.Code, w.Body)
	}
	var got map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if _, ok := got["src_pool_spread"]; !ok || got["src_pool_spread"] != "" {
		t.Fatalf("GET src_pool_spread = %#v, want \"\"", got["src_pool_spread"])
	}

	if w := do(s, "PUT", api+"tunnels/t1/settings", `{"set":{"src-pool-spread":"false"}}`, xr, ck); w.Code != 200 {
		t.Fatalf("PUT set false: %d %s", w.Code, w.Body)
	}
	if stored.SrcPoolSpread != "false" || saves != 1 {
		t.Fatalf("stored=%+v saves=%d", stored, saves)
	}

	w = do(s, "GET", api+"tunnels/t1/settings", "", nil, ck)
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got["src_pool_spread"] != "false" {
		t.Fatalf("GET after false: %v %#v", err, got["src_pool_spread"])
	}

	if w := do(s, "PUT", api+"tunnels/t1/settings", `{"src_pool_spread":"true"}`, xr, ck); w.Code != 200 {
		t.Fatalf("PUT top-level true: %d %s", w.Code, w.Body)
	}
	if stored.SrcPoolSpread != "" || saves != 2 {
		t.Fatalf("stored=%+v saves=%d", stored, saves)
	}

	if w := do(s, "PUT", api+"tunnels/t1/settings", `{"set":{"src-pool-spread":"yes"}}`, xr, ck); w.Code != 400 {
		t.Fatalf("PUT invalid: got %d, want 400 (%s)", w.Code, w.Body)
	}
}

func TestAPIIPRoles(t *testing.T) {
	s, cfg := newTestServer(t, "")
	s.be = ipRoleBackend{}
	ck := signIn(t, s, "")
	want := map[string]string{"192.0.2.1": "user", "2001:db8::1": "tunnel"}
	body := `{"roles":{"192.0.2.1":"user","2001:0db8::1":"tunnel","192.0.2.2":"both"}}`
	for _, method := range []string{"PUT", "GET"} {
		w := do(s, method, api+"ip-roles", body, xr, ck)
		var res struct {
			IPs   []LocalIP
			Roles map[string]string
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &res) != nil || !maps.Equal(res.Roles, want) {
			t.Fatalf("%s: %d %s", method, w.Code, w.Body)
		}
		if method == "GET" && !slices.Equal(res.IPs, s.be.LocalIPs()) {
			t.Errorf("wrong interfaces: %v", res.IPs)
		}
		body = ""
	}
	for _, bad := range []string{`{}`, `{"roles":null}`, `{"roles":{"bad":"user"}}`, `{"roles":{"192.0.2.1":"bad"}}`} {
		if w := do(s, "PUT", api+"ip-roles", bad, xr, ck); w.Code != 400 {
			t.Errorf("invalid request %s: %d", bad, w.Code)
		}
	}
	saved, err := LoadConfig(cfg.file)
	if err != nil || !maps.Equal(saved.IPRoles, want) || !maps.Equal(s.ipRoles(), want) {
		t.Fatalf("saved roles: %v, %v", s.ipRoles(), err)
	}
	if w := do(s, "PUT", api+"ip-roles", `{"roles":{}}`, xr, ck); w.Code != 200 || len(s.ipRoles()) != 0 {
		t.Fatalf("clear: %d %s", w.Code, w.Body)
	}
}

func TestPeerPoolSettings(t *testing.T) {
	got, ok := NormalizePeerPool([]string{" [2001:0db8::2] ", "2001:db8::2", "192.0.2.2:0443", "192.0.2.2:443"})
	if !ok || !slices.Equal(got, []string{"2001:db8::2", "192.0.2.2:443"}) {
		t.Fatal(got)
	}
	for _, v := range []TunnelIPConfig{{PeerIP: "bad"}, {PeerPool: []string{"::1]"}}, {PeerPoolMode: "random"}} {
		if v.empty() || v.Normalize() == nil {
			t.Fatal(v)
		}
	}
	s, _ := newTestServer(t, "")
	ck := signIn(t, s, "")
	defer RegisterTunnelIPConfig(readTunnelIPs, saveTunnelIPs)
	var stored TunnelIPConfig
	RegisterTunnelIPConfig(func(string) TunnelIPConfig { return stored }, func(_ string, v TunnelIPConfig) error { stored = v; return nil })
	for i, body := range []string{`{"peer_ip":"2001:0db8::1","peer_pool":["192.0.2.1","192.0.2.2"],"peer_pool_mode":"balanced"}`, `{"set":{"peer-pool":"","peer-ip":"192.0.2.3"}}`, `{"set":{"peer-pool":"192.0.2.1,192.0.2.2"}}`, `{"peer_pool":[]}`} {
		w := do(s, "PUT", api+"tunnels/t1/settings", body, xr, ck)
		if w.Code != 200 || len(stored.PeerPool) != 2*(1-i%2) || stored.PeerPoolMode != "balanced" || stored.PeerIP != []string{"2001:db8::1", "192.0.2.3", "192.0.2.3", "192.0.2.3"}[i] {
			t.Fatalf("%s: %s %+v", body, w.Body, stored)
		}
	}
}
