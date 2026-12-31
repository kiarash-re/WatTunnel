package mgr

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestApplyTunnelIPConfigSetAndUnset(t *testing.T) {
	dir := setTempConf(t)
	if err := os.WriteFile(filepath.Join(dir, "ir.yml"), []byte("mode: client\ncarrier: tls\npeer: 198.51.100.9:443\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	err := ApplyTunnelIPConfig(
		"ir",
		"192.0.2.10, 2001:db8::10",
		[]string{"192.0.2.20", "2001:db8::20"},
		"adaptive",
		"198.51.100.9:443",
		"[2001:db8:9::9]:443",
	)
	if err != nil {
		t.Fatalf("ApplyTunnelIPConfig set: %v", err)
	}

	if got := Cfg("ir", "bind"); got != "192.0.2.10,2001:db8::10" {
		t.Errorf("bind = %q, want 192.0.2.10,2001:db8::10", got)
	}
	if got := Cfg("ir", "src-pool"); got != "192.0.2.20,2001:db8::20" {
		t.Errorf("src-pool = %q, want 192.0.2.20,2001:db8::20", got)
	}
	if got := Cfg("ir", "src-pool-mode"); got != "adaptive" {
		t.Errorf("src-pool-mode = %q, want adaptive", got)
	}
	if got := Cfg("ir", "peer-v4"); got != "198.51.100.9:443" {
		t.Errorf("peer-v4 = %q, want 198.51.100.9:443", got)
	}
	if got := Cfg("ir", "peer-v6"); got != "[2001:db8:9::9]:443" {
		t.Errorf("peer-v6 = %q, want [2001:db8:9::9]:443", got)
	}

	rt := tunnelIPs("ir")
	if rt.Bind != "192.0.2.10,2001:db8::10" || !reflect.DeepEqual(rt.SrcPool, []string{"192.0.2.20", "2001:db8::20"}) ||
		rt.SrcPoolMode != "adaptive" || rt.PeerV4 != "198.51.100.9:443" || rt.PeerV6 != "[2001:db8:9::9]:443" {
		t.Fatalf("tunnelIPs round-trip mismatch: %+v", rt)
	}

	// Unset all fields and ensure none remain in the yml.
	if err := ApplyTunnelIPConfig("ir", "", nil, "", "", ""); err != nil {
		t.Fatalf("ApplyTunnelIPConfig unset: %v", err)
	}
	raw := mustRead(filepath.Join(dir, "ir.yml"))
	for _, k := range []string{"bind", "src-pool", "src-pool-mode", "peer-v4", "peer-v6"} {
		if Cfg("ir", k) != "" || strings.Contains(raw, k+":") {
			t.Errorf("key %q was not unset:\n%s", k, raw)
		}
	}
}

func TestApplyTunnelIPConfigPathTraversalAndValidation(t *testing.T) {
	parent := t.TempDir()
	conf := filepath.Join(parent, "conf")
	if err := os.MkdirAll(conf, 0o700); err != nil {
		t.Fatal(err)
	}
	old := P.Conf
	P.Conf = conf
	t.Cleanup(func() { P.Conf = old })

	// Create a file outside conf and one inside conf to prove traversal cannot reach outside.
	outside := filepath.Join(parent, "outside.yml")
	if err := os.WriteFile(outside, []byte("mode: client\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(conf, "ir.yml"), []byte("mode: client\ncarrier: tls\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, badName := range []string{"", ".", "..", "../outside", "sub/ir", `a\b`} {
		err := ApplyTunnelIPConfig(badName, "192.0.2.1", nil, "", "", "")
		if err == nil || !strings.Contains(err.Error(), "invalid tunnel name") {
			t.Errorf("name %q: err = %v, want invalid tunnel name", badName, err)
		}
	}
	if got := mustRead(outside); got != "mode: client\n" {
		t.Fatalf("outside file was modified: %q", got)
	}

	if err := ApplyTunnelIPConfig("ghost", "192.0.2.1", nil, "", "", ""); err == nil || !strings.Contains(err.Error(), "no such tunnel") {
		t.Errorf("missing tunnel err = %v, want no such tunnel", err)
	}

	for _, tc := range []struct {
		name                             string
		bind                             string
		pool                             []string
		mode, peerV4, peerV6             string
		wantSubstr                       string
	}{
		{"bad bind", "not-an-ip", nil, "", "", "", "invalid bind"},
		{"bad src-pool", "", []string{"192.0.2.1", "bad"}, "", "", "", "invalid source pool"},
		{"bad src-pool-mode", "", nil, "round-robin", "", "", "invalid source pool mode"},
		{"ipv6 in peer-v4", "", nil, "", "[2001:db8::1]:443", "", "invalid peer address family"},
		{"ipv4 in peer-v6", "", nil, "", "", "198.51.100.9:443", "invalid peer address family"},
		{"bad peer port", "", nil, "", "198.51.100.9:0", "", "invalid peer port"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := ApplyTunnelIPConfig("ir", tc.bind, tc.pool, tc.mode, tc.peerV4, tc.peerV6)
			if err == nil || !strings.Contains(err.Error(), tc.wantSubstr) {
				t.Fatalf("err = %v, want substring %q", err, tc.wantSubstr)
			}
		})
	}
}

func TestVBindAndCheckOptionMultiIP(t *testing.T) {
	InitColor(false, 8)
	dir := setTempConf(t)
	if err := os.WriteFile(filepath.Join(dir, "ir.yml"), []byte("mode: client\ncarrier: tls\npeer: 198.51.100.9:443\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	bindOpt := Option{
		Key:     "bind",
		Label:   "Listen on",
		Choices: []OptChoice{{Value: ""}, {Value: "127.0.0.1"}},
		Custom:  &OptRange{IP: true},
	}

	validMulti := []string{
		"0.0.0.0",
		"::",
		"10.0.0.5",
		"[::1]",
		"10.0.0.5,2001:db8::1",
		"10.0.0.5, [2001:db8::1]",
		"192.0.2.1,192.0.2.2,2001:db8::1",
	}
	for _, v := range validMulti {
		if !vBind(v) {
			t.Errorf("vBind(%q) = false, want true", v)
		}
		if err := CheckOption(bindOpt, v); err != nil {
			t.Errorf("CheckOption(bind, %q) = %v, want nil", v, err)
		}
	}

	// Empty is accepted by CheckOption (unset / every address) but rejected by vBind.
	if vBind("") {
		t.Error("vBind(\"\") = true, want false")
	}
	if err := CheckOption(bindOpt, ""); err != nil {
		t.Errorf("CheckOption(bind, \"\") = %v, want nil", err)
	}

	invalid := []string{
		"host",
		"off",
		"auto",
		"0",
		"10.0.0.5,",
		",10.0.0.5",
		"10.0.0.5,,10.0.0.6",
		"10.0.0.5,10.0.0.5",
		"[2001:db8::01],2001:db8::1",
		"[10.0.0.5]",
		"10.0.0.5,not-an-ip",
	}
	for _, v := range invalid {
		if vBind(v) {
			t.Errorf("vBind(%q) = true, want false", v)
		}
		if err := CheckOption(bindOpt, v); err == nil {
			t.Errorf("CheckOption(bind, %q) = nil, want error", v)
		}
	}

	if err := SetTunnelOptions("ir", map[string]string{"bind": "10.0.0.5, [2001:db8::1]"}); err != nil {
		t.Fatalf("SetTunnelOptions multi-IP bind: %v", err)
	}
	if got := Cfg("ir", "bind"); got != "10.0.0.5,2001:db8::1" {
		t.Fatalf("normalized bind = %q, want 10.0.0.5,2001:db8::1", got)
	}
}
