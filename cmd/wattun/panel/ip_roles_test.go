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
		{PeerV4: "2001:db8::2"}, {PeerV6: "192.0.2.1"}, {PeerV4: "192.0.2.1:0"},
		{PeerV6: "[2001:db8::1]:65536"}, {PeerV4: "host:80"}, {PeerV4: "edge.example.org"},
	} {
		if err := bad.Normalize(); err == nil {
			t.Errorf("accepted invalid settings: %+v", bad)
		}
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
