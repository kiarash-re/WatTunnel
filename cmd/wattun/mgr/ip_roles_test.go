package mgr

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/JohnWatsoon/WatTunnel/cmd/wattun/panel"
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
		name                 string
		bind                 string
		pool                 []string
		mode, peerV4, peerV6 string
		wantSubstr           string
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

func reverseSyncSetup(t *testing.T, config string) *[]map[string]any {
	t.Helper()
	writeTestYml(t, setTempConf(t), "ir", "mode: client\n"+config)
	oldTwin, oldCall, oldIP := ipRolesTwin, ipRolesKharejCall, ipRolesOwnIP
	t.Cleanup(func() {
		ipRolesTwin, ipRolesKharejCall, ipRolesOwnIP = oldTwin, oldCall, oldIP
	})
	ipRolesTwin = func(name string, names []string) string {
		if name != "ir" || names != nil {
			t.Fatalf("unexpected twin lookup: %q, %v", name, names)
		}
		return "kh"
	}
	ipRolesOwnIP = func() string { return "192.0.2.99" }
	var edits []map[string]any
	ipRolesKharejCall = func(via, cmd string, args map[string]any) (map[string]any, string, error) {
		if via != "ir" || cmd != "tunnel.edit" || args["name"] != "kh" {
			t.Fatalf("unexpected call: %q %q %v", via, cmd, args)
		}
		edits = append(edits, args)
		return nil, "", nil
	}
	return &edits
}

func TestSyncReverseSrcPool(t *testing.T) {
	const reverse = "reverse: true\ncarrier: tls\nlisten: \":4443\"\n"
	const pool = "src-pool: 2001:db8::2,192.0.2.1,192.0.2.9\n"
	for _, tc := range []struct {
		name, cfg string
		set       map[string]string
		drop      []string
	}{
		{"full", reverse + pool + "src-pool-mode: adaptive\n", map[string]string{
			"peer": "[2001:db8::2]:4443,192.0.2.1:4443,192.0.2.9:4443", "peer-mode": "adaptive",
		}, []string{"peer-tls"}},
		{"bonded", "carrier: udp+h2c-rev+tls-rev\nlisten-h2c-rev: 0.0.0.0:20443\nlisten-tls-rev: [::]:20444\n" + pool, map[string]string{
			"peer-h2c-rev": "[2001:db8::2]:20443,192.0.2.1:20443,192.0.2.9:20443",
			"peer-tls-rev": "192.0.2.1:20444,192.0.2.9:20444,[2001:db8::2]:20444",
			"peer-mode":    "active-backup",
		}, nil},
		{"single", reverse + "src-ip: 192.0.2.7\n", map[string]string{"peer": "192.0.2.7:4443"}, []string{"peer-mode", "peer-tls"}},
		{"one pool member", reverse + "src-pool: 2001:db8::7\nsrc-ip: 192.0.2.7\n", map[string]string{"peer": "[2001:db8::7]:4443"}, []string{"peer-mode", "peer-tls"}},
		{"auto", reverse, map[string]string{"peer": "192.0.2.99:4443"}, []string{"peer-mode", "peer-tls"}},
		{"direct", "carrier: udp+tls\n" + pool, nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			edits := reverseSyncSetup(t, tc.cfg)
			if note, err := SyncReverseSrcPool("ir"); err != nil || note != "" {
				t.Fatalf("sync: %q, %v", note, err)
			}
			var want []map[string]any
			if tc.set != nil {
				args := map[string]any{"name": "kh", "set": tc.set}
				if len(tc.drop) > 0 {
					args["drop"] = tc.drop
				}
				want = append(want, args)
			}
			if !reflect.DeepEqual(*edits, want) {
				t.Fatalf("edits = %v, want %v", *edits, want)
			}
		})
	}
}

func TestSyncReverseLegacyExit(t *testing.T) {
	for _, tc := range []struct{ name, cfg, peer string }{
		{"set", "src-pool: 2001:db8::1,192.0.2.7\n", "[2001:db8::1]:4443,192.0.2.7:4443"},
		{"drop", "src-ip: 192.0.2.7\n", "192.0.2.7:4443"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			edits := reverseSyncSetup(t, "reverse: true\nlisten: :4443\n"+tc.cfg)
			record := ipRolesKharejCall
			ipRolesKharejCall = func(via, cmd string, args map[string]any) (map[string]any, string, error) {
				record(via, cmd, args)
				if len(*edits) == 1 {
					return map[string]any{"key": "peer-mode"}, "unknown config key", nil
				}
				return nil, "", nil
			}
			if note, err := SyncReverseSrcPool("ir"); err != nil || note == "" || len(*edits) != 2 {
				t.Fatalf("sync: %q, %v, edits=%v", note, err, *edits)
			}
			first := (*edits)[0]
			if tc.name == "set" && first["set"].(map[string]string)["peer-mode"] != "active-backup" || tc.name == "drop" && !reflect.DeepEqual(first["drop"], []string{"peer-mode"}) {
				t.Fatalf("first edit = %v", first)
			}
			want := map[string]any{"name": "kh", "set": map[string]string{"peer": tc.peer}}
			if !reflect.DeepEqual((*edits)[1], want) {
				t.Fatalf("retry = %v, want %v", (*edits)[1], want)
			}
		})
	}
}

func TestSyncReverseNoTwinOrInvalidListen(t *testing.T) {
	edits := reverseSyncSetup(t, "carrier: tls+tcp-rev\nlisten-tcp-rev: :65536\n")
	if _, err := SyncReverseSrcPool("ir"); err == nil {
		t.Fatal("accepted invalid listen port")
	}
	ipRolesTwin = func(string, []string) string { return "" }
	if note, err := SyncReverseSrcPool("ir"); err != nil || note != "" || len(*edits) != 0 {
		t.Fatalf("unpaired: %q, %v, edits=%v", note, err, *edits)
	}
}

func TestApplyTunnelIPConfigReverseOffline(t *testing.T) {
	edits := reverseSyncSetup(t, "reverse: true\nlisten: :4443\n")
	record := ipRolesKharejCall
	ipRolesKharejCall = func(via, cmd string, args map[string]any) (map[string]any, string, error) {
		record(via, cmd, args)
		return nil, "", os.ErrDeadlineExceeded
	}
	if err := ApplyTunnelIPConfig("ir", "", []string{"2001:db8::7", "192.0.2.2"}, "balanced", "", ""); err != nil {
		t.Fatal(err)
	}
	if len(*edits) != 1 || Cfg("ir", "src-pool") != "2001:db8::7,192.0.2.2" || Cfg("ir", "src-pool-mode") != "balanced" {
		t.Fatalf("edits=%v, local=%+v", *edits, tunnelIPs("ir"))
	}
}

func TestSyncReverseUnrelatedRefusal(t *testing.T) {
	edits := reverseSyncSetup(t, "reverse: true\nlisten: :4443\nsrc-pool: 192.0.2.1,192.0.2.2\n")
	record := ipRolesKharejCall
	ipRolesKharejCall = func(via, cmd string, args map[string]any) (map[string]any, string, error) {
		record(via, cmd, args)
		return nil, "permission denied", nil
	}
	if _, err := SyncReverseSrcPool("ir"); err == nil || !strings.Contains(err.Error(), "permission denied") || len(*edits) != 1 {
		t.Fatalf("refusal: %v, edits=%v", err, *edits)
	}
}

func TestApplyTunnelIPConfigRestoreSingle(t *testing.T) {
	edits := reverseSyncSetup(t, "reverse: true\nlisten: :4443\nsrc-pool: 192.0.2.1,192.0.2.2\nsrc-pool-mode: balanced\n")
	v := tunnelIPs("ir")
	single := "[2001:db8::8]"
	v.SrcPool, v.SrcPoolMode, v.ReverseSrcIP = nil, "", &single
	if err := applyTunnelIPConfig("ir", v); err != nil {
		t.Fatal(err)
	}
	want := []map[string]any{{"name": "kh", "set": map[string]string{"peer": "[2001:db8::8]:4443"}, "drop": []string{"peer-mode"}}}
	if !reflect.DeepEqual(*edits, want) || Cfg("ir", "src-ip") != "2001:db8::8" || Cfg("ir", "src-pool") != "" || Cfg("ir", "src-pool-mode") != "" {
		t.Fatalf("unexpected single-IP revert: %v, local=%+v", *edits, tunnelIPs("ir"))
	}
}

func TestRotateIPs(t *testing.T) {
	three := []string{"2001:db8::1", "192.0.2.1", "192.0.2.2"}
	for offset, want := range [][]string{
		{"2001:db8::1", "192.0.2.1", "192.0.2.2"},
		{"192.0.2.1", "192.0.2.2", "2001:db8::1"},
		{"192.0.2.2", "2001:db8::1", "192.0.2.1"},
		{"2001:db8::1", "192.0.2.1", "192.0.2.2"},
	} {
		if got := rotateIPs(three, offset); !reflect.DeepEqual(got, want) {
			t.Errorf("rotateIPs(three, %d) = %v, want %v", offset, got, want)
		}
	}

	two := []string{"2001:db8::1", "192.0.2.1"}
	for offset, want := range [][]string{
		{"2001:db8::1", "192.0.2.1"},
		{"192.0.2.1", "2001:db8::1"},
		{"2001:db8::1", "192.0.2.1"},
	} {
		if got := rotateIPs(two, offset); !reflect.DeepEqual(got, want) {
			t.Errorf("rotateIPs(two, %d) = %v, want %v", offset, got, want)
		}
	}

	one := []string{"2001:db8::1"}
	gotOne := rotateIPs(one, 2)
	if !reflect.DeepEqual(gotOne, one) {
		t.Fatalf("rotateIPs(one, 2) = %v, want %v", gotOne, one)
	}
	gotOne[0] = "192.0.2.9"
	if one[0] != "2001:db8::1" {
		t.Fatalf("rotateIPs(one) aliased input slice")
	}

	if got := rotateIPs(nil, 1); len(got) != 0 {
		t.Fatalf("rotateIPs(nil, 1) = %v, want empty", got)
	}
	if got := rotateIPs([]string{}, 1); len(got) != 0 {
		t.Fatalf("rotateIPs([], 1) = %v, want empty", got)
	}
}

func TestSyncReverseSrcPoolMultiCarrierSpread(t *testing.T) {
	const base = "reverse: true\ncarrier: grpc+tls+h2\nlisten-grpc: \":4001\"\nlisten-tls: \":4002\"\nlisten-h2: \":4003\"\n"
	const pool3 = "src-pool: 2001:db8::1,192.0.2.1,192.0.2.2\n"
	const pool2 = "src-pool: 2001:db8::1,192.0.2.1\n"

	for _, tc := range []struct {
		name, cfg string
		set       map[string]string
	}{
		{
			name: "default spread 3 IPs 3 carriers",
			cfg:  base + pool3,
			set: map[string]string{
				"peer-grpc": "[2001:db8::1]:4001,192.0.2.1:4001,192.0.2.2:4001",
				"peer-tls":  "192.0.2.1:4002,192.0.2.2:4002,[2001:db8::1]:4002",
				"peer-h2":   "192.0.2.2:4003,[2001:db8::1]:4003,192.0.2.1:4003",
				"peer-mode": "active-backup",
			},
		},
		{
			name: "spread disabled",
			cfg:  base + pool3 + "src-pool-spread: false\n",
			set: map[string]string{
				"peer-grpc": "[2001:db8::1]:4001,192.0.2.1:4001,192.0.2.2:4001",
				"peer-tls":  "[2001:db8::1]:4002,192.0.2.1:4002,192.0.2.2:4002",
				"peer-h2":   "[2001:db8::1]:4003,192.0.2.1:4003,192.0.2.2:4003",
				"peer-mode": "active-backup",
			},
		},
		{
			name: "2 IPs across 3 carriers",
			cfg:  base + pool2,
			set: map[string]string{
				"peer-grpc": "[2001:db8::1]:4001,192.0.2.1:4001",
				"peer-tls":  "192.0.2.1:4002,[2001:db8::1]:4002",
				"peer-h2":   "[2001:db8::1]:4003,192.0.2.1:4003",
				"peer-mode": "active-backup",
			},
		},
		{
			name: "portless icmp leg skipped",
			cfg:  "reverse: true\ncarrier: icmp+grpc+tls\nlisten-grpc: \":4001\"\nlisten-tls: \":4002\"\n" + pool2,
			set: map[string]string{
				"peer-grpc": "[2001:db8::1]:4001,192.0.2.1:4001",
				"peer-tls":  "192.0.2.1:4002,[2001:db8::1]:4002",
				"peer-mode": "active-backup",
			},
		},
		{
			name: "fallback to listen when listen-grpc omitted",
			cfg:  "reverse: true\ncarrier: grpc+tls\nlisten: \":4001\"\nlisten-tls: \":4002\"\n" + pool2,
			set: map[string]string{
				"peer-grpc": "[2001:db8::1]:4001,192.0.2.1:4001",
				"peer-tls":  "192.0.2.1:4002,[2001:db8::1]:4002",
				"peer-mode": "active-backup",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			edits := reverseSyncSetup(t, tc.cfg)
			if note, err := SyncReverseSrcPool("ir"); err != nil || note != "" {
				t.Fatalf("sync: %q, %v", note, err)
			}
			want := []map[string]any{{"name": "kh", "set": tc.set}}
			if !reflect.DeepEqual(*edits, want) {
				t.Fatalf("edits = %v, want %v", *edits, want)
			}
		})
	}
}

func TestApplyTunnelIPConfigSrcPoolSpread(t *testing.T) {
	dir := setTempConf(t)
	if err := os.WriteFile(filepath.Join(dir, "ir.yml"), []byte("mode: client\ncarrier: grpc+tls\nreverse: true\nlisten-grpc: \":4001\"\nlisten-tls: \":4002\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	v := tunnelIPs("ir")
	v.SrcPool = []string{"2001:db8::1", "192.0.2.1"}
	v.SrcPoolSpread = "false"
	if err := applyTunnelIPConfig("ir", v); err != nil {
		t.Fatal(err)
	}
	if got := Cfg("ir", "src-pool-spread"); got != "false" {
		t.Fatalf("src-pool-spread = %q, want false", got)
	}
	if rt := tunnelIPs("ir"); rt.SrcPoolSpread != "false" {
		t.Fatalf("tunnelIPs SrcPoolSpread = %q, want false", rt.SrcPoolSpread)
	}
	// ApplyTunnelIPConfig must preserve existing src-pool-spread.
	if err := ApplyTunnelIPConfig("ir", "", []string{"2001:db8::1", "192.0.2.1"}, "active-backup", "", ""); err != nil {
		t.Fatal(err)
	}
	if got := Cfg("ir", "src-pool-spread"); got != "false" {
		t.Fatalf("ApplyTunnelIPConfig clobbered src-pool-spread: got %q, want false", got)
	}
	v.SrcPoolSpread = "true"
	if err := applyTunnelIPConfig("ir", v); err != nil {
		t.Fatal(err)
	}
	if got := Cfg("ir", "src-pool-spread"); got != "" {
		t.Fatalf("src-pool-spread after true = %q, want empty", got)
	}
}

func TestSyncReverseSrcPoolCollapseAndSuffixes(t *testing.T) {
	const pool2 = "src-pool: 2001:db8::1,192.0.2.1\n"
	for _, tc := range []struct {
		name, cfg string
		set       map[string]string
		drop      []string
	}{
		{
			name: "collapsed single full-reverse uses listen-tls and drops peer-tls",
			cfg:  "reverse: true\ncarrier: tls\nlisten-tls: \":31777\"\n" + pool2,
			set: map[string]string{
				"peer":      "[2001:db8::1]:31777,192.0.2.1:31777",
				"peer-mode": "active-backup",
			},
			drop: []string{"peer-tls"},
		},
		{
			name: "suffixed full-reverse legs normalize keys and skip icmp:up",
			cfg:  "reverse: true\ncarrier: icmp:up+grpc:down+tls:up\nlisten-grpc: \":4001\"\nlisten-tls: \":4002\"\n" + pool2,
			set: map[string]string{
				"peer-grpc": "[2001:db8::1]:4001,192.0.2.1:4001",
				"peer-tls":  "192.0.2.1:4002,[2001:db8::1]:4002",
				"peer-mode": "active-backup",
			},
		},
		{
			name: "suffixed hybrid reverse legs normalize keys",
			cfg:  "carrier: udp+h2c-rev:up+tls-rev:down\nlisten-h2c-rev: \":20443\"\nlisten-tls-rev: \":20444\"\n" + pool2,
			set: map[string]string{
				"peer-h2c-rev": "[2001:db8::1]:20443,192.0.2.1:20443",
				"peer-tls-rev": "192.0.2.1:20444,[2001:db8::1]:20444",
				"peer-mode":    "active-backup",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			edits := reverseSyncSetup(t, tc.cfg)
			if note, err := SyncReverseSrcPool("ir"); err != nil || note != "" {
				t.Fatalf("sync: %q, %v", note, err)
			}
			wantArgs := map[string]any{"name": "kh", "set": tc.set}
			if len(tc.drop) > 0 {
				wantArgs["drop"] = tc.drop
			}
			want := []map[string]any{wantArgs}
			if !reflect.DeepEqual(*edits, want) {
				t.Fatalf("edits = %v, want %v", *edits, want)
			}
		})
	}
}

func TestPeerHostReplacement(t *testing.T) {
	for in, want := range map[string]string{"": "", "[::1]:443": "[2001:db8::2]:443", "192.0.2.1": "2001:db8::2", "::1": "2001:db8::2", "a:9,b:10": "[2001:db8::2]:9,b:10"} {
		if got := replacePeerHost(in, "2001:db8::2"); got != want {
			t.Errorf("%s => %s, want %s", in, got, want)
		}
	}
}
func TestFullPeerIPSettings(t *testing.T) {
	dir := setTempConf(t)
	if err := os.WriteFile(filepath.Join(dir, "ir.yml"), []byte("mode: client\ncarrier: tls\npeer: 192.0.2.1:443,192.0.2.2:443\n"), 0600); err != nil {
		t.Fatal(err)
	}
	v := panel.TunnelIPConfig{PeerIP: "2001:0db8::3", PeerPool: []string{"192.0.2.3", "[2001:db8::4]:8443"}, PeerPoolMode: "adaptive", SrcPool: []string{"192.0.2.10"}}
	if err := ApplyFullTunnelIPConfig("ir", v); err != nil {
		t.Fatal(err)
	}
	got := tunnelIPs("ir")
	if got.PeerIP != "2001:db8::3" || !reflect.DeepEqual(got.PeerPool, v.PeerPool) || got.PeerPoolMode != "adaptive" || Cfg("ir", "peer") != "[2001:db8::3]:443,192.0.2.2:443" {
		t.Fatal(got, Cfg("ir", "peer"))
	}
	if mode, _ := BondPaths("ir"); mode != "adaptive" {
		t.Fatal(mode)
	}
	got.PeerPool = nil
	got.PeerPoolMode = ""
	if err := ApplyFullTunnelIPConfig("ir", got); err != nil {
		t.Fatal(err)
	}
	if len(tunnelIPs("ir").PeerPool) != 0 || Cfg("ir", "peer-pool-mode") != "" {
		t.Fatal(tunnelIPs("ir"))
	}
}
