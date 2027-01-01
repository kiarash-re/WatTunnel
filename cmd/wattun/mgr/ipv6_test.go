package mgr

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/JohnWatsoon/WatTunnel/internal/sysutil"
)

const (
	x4, x6 = "198.51.100.9", "2001:db8:9::9" // the exit server
	h4, h6 = "192.0.2.77", "2001:db8:5::5"   // this one
)

// ip6Env is one entry server with tunnel "t" (YML) whose restarts and link checks are played by the test.
func ip6Env(t *testing.T, yml string, exit func(cmd string, args map[string]any) (ScepterResult, error)) (up *bool, restarts *int) {
	t.Helper()
	oldP, oldR, oldL, oldT, oldH, oldProbe, oldD, oldPoll, oldIP := P, ip6Restart, ip6Link, ip6Test, ip6Here, ip6Probe, scepterDial, reversePoll, p2PublicIP
	oldOut, oldErr := Stdout, Stderr
	t.Cleanup(func() {
		P, ip6Restart, ip6Link, ip6Test, ip6Here, ip6Probe, scepterDial, reversePoll, p2PublicIP = oldP, oldR, oldL, oldT, oldH, oldProbe, oldD, oldPoll, oldIP
		Stdout, Stderr = oldOut, oldErr
	})
	P.Conf, P.Run = t.TempDir(), t.TempDir()
	Stdout, Stderr = &strings.Builder{}, &strings.Builder{}
	up, restarts = new(bool), new(int)
	*up = true
	ip6Restart = func(string) error { *restarts++; return nil }
	ip6Link = func(string, int) bool { return *up }
	ip6Here = func() string { return h6 }
	ip6Probe = func(context.Context, string) []sysutil.IPv6ProbeResult { return nil }
	p2PublicIP = func() string { return h4 }
	reversePoll = time.Millisecond
	scepterDial = func(string) (ScepterClient, error) { return ip6Exit(exit), nil }
	twinMu.Lock()
	twins["t"] = "t"
	twinMu.Unlock()
	t.Cleanup(func() { resetTwin("t") })
	if err := os.WriteFile(filepath.Join(P.Conf, "t.yml"), []byte(yml), 0o600); err != nil {
		t.Fatal(err)
	}
	return up, restarts
}

type ip6Exit func(cmd string, args map[string]any) (ScepterResult, error)

func (f ip6Exit) Call(cmd string, args map[string]any) (ScepterResult, error) {
	if cmd == "scepter.hello" {
		return ScepterResult{Params: map[string]any{"host": map[string]any{"ip": x4, "ip6": x6, "tunnel": "t"}}}, nil
	}
	if f == nil {
		return ScepterResult{}, errors.New("not expected: " + cmd)
	}
	return f(cmd, args)
}

func ymlOf(n string) string { return mustRead(filepath.Join(P.Conf, n+".yml")) }

// On, off: the legs that can cross IPv6 move and the others stay; off gives the same file back, byte for byte; in
// between it is still the same exit server for everything that tells servers apart by address.
func TestIPv6OnOff(t *testing.T) {
	for _, c := range []struct{ yml, on string }{
		{"mode: client\ncarrier: gre-plain\npeer: " + x4 + "\n", "peer: " + x6},
		{"mode: client\ncarrier: tls\npeer: " + x4 + ":443\nports:\n  - 1:2\n", "peer: [" + x6 + "]:443"},
		{"mode: client\ncarrier: icmp+tls+udp\npeer: " + x4 + "\npeer-icmp: " + x4 + "\npeer-tls: " + x4 + ":443\npeer-udp: " + x4 + ":53\n",
			"peer: " + x4 + "\npeer-icmp: " + x4 + "\npeer-tls: [" + x6 + "]:443\npeer-udp: [" + x6 + "]:53"},
	} {
		up, _ := ip6Env(t, c.yml, nil)
		if err := ipv6On("t", ""); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(ymlOf("t"), c.on) {
			t.Fatalf("on:\n%s\nwant %s", ymlOf("t"), c.on)
		}
		if h := PairHost("t"); h != x4 {
			t.Fatalf("on IPv6 the exit server became another one: %s", h)
		}
		if !IPv6Of("t").Link || mainHost(x6) != x4 {
			t.Fatal("the state does not say IPv6")
		}
		*up = false // off is off, linked or not
		_ = ipv6Off("t", "")
		if ymlOf("t") != c.yml || IPv6Of("t").Link {
			t.Fatalf("off left:\n%s", ymlOf("t"))
		}
	}
}

func TestIPv6NoLinkGoesBack(t *testing.T) {
	yml := "mode: client\ncarrier: tls\npeer: " + x4 + ":443\n"
	up, restarts := ip6Env(t, yml, nil)
	*up = false
	if err := ipv6On("t", ""); err == nil || !strings.Contains(err.Error(), "IPv4") {
		t.Fatalf("err = %v", err)
	}
	if ymlOf("t") != yml || IPv6Of("t").Link || *restarts != 2 {
		t.Fatalf("not back on IPv4 (restarts %d):\n%s", *restarts, ymlOf("t"))
	}
	// auto-heal's fallback leaves a tunnel on IPv6 that IPv4 does not bring up either, and says why once it does
	*up = true
	_ = ipv6On("t", x6)
	*up = false
	if err := ipv6Cmd("t", "fallback", ""); err == nil || !IPv6Of("t").Link || !strings.Contains(ymlOf("t"), x6) {
		t.Fatalf("fallback with both down: %v\n%s", err, ymlOf("t"))
	}
	*up = true
	if err := ipv6Cmd("t", "fallback", ""); err != nil || ymlOf("t") != yml || IPv6Of("t").Note == "" {
		t.Fatalf("fallback: %v\n%s", err, ymlOf("t"))
	}
}

// A carrier that is IPv4 only needs a test; when that ends on one again nothing has changed.
func TestIPv6TestsAnIPv4OnlyCarrier(t *testing.T) {
	yml := "mode: client\ncarrier: icmp\npeer: " + x4 + "\n"
	ip6Env(t, yml, nil)
	if st := IPv6Of("t"); !st.Test || st.Why != "" {
		t.Fatalf("%+v", st)
	}
	ip6Test = func(string) error { return nil }
	if err := ipv6On("t", ""); err == nil || ymlOf("t") != yml || IPv6Of("t").Link {
		t.Fatalf("a test without a result switched it on: %v", err)
	}
	ip6Test = func(n string) error {
		if tok := ip6Tok(n, Token{Peer: x4, SNI: "cdn.example.com"}); tok.Peer != x6 || tok.SNI != "" {
			t.Fatalf("the test plan has %+v", tok)
		}
		_ = SetValue(n, "carrier", "tls")
		_ = SetValue(n, "peer", JoinHP(x6, "443"))
		ip6Tidy(n)
		return nil
	}
	if err := ipv6On("t", ""); err != nil || !IPv6Of("t").Link {
		t.Fatalf("%v", err)
	}
	_ = SetValue("t", "peer", "192.0.2.1:443") // moved to another address: no longer this switch's business
	if ip6Tidy("t"); IPv6Of("t").Link || PairHost("t") != "192.0.2.1" {
		t.Fatal("a stale switch stayed")
	}
}

// The rows of a carrier test over IPv6 are the ones that can cross it.
func TestIPv6TestRows(t *testing.T) {
	ip6Env(t, "mode: client\ncarrier: tls\npeer: "+x4+":443\n", nil)
	oldPre, oldVer, oldNI := atPreset, engineVer, NI
	defer func() { atPreset, engineVer, NI = oldPre, oldVer, oldNI }()
	engineVer = func() string { return "5.0.2" }
	atPreset = "all"
	tok := Token{Peer: x6, Auto: "d=udp:1001,tcp:1002,gre,gre-plain,gre-tcp-plain,ipip,gre-tcp,ptcp:1003,spray:1004,vxlan:1005,sit;r=tcp:1006,udp:1007"}
	rows := func() (out []string) {
		autoVariants(tok)
		for _, v := range av {
			if !carrierIPv6(v.Car) {
				t.Fatalf("%s cannot cross IPv6", v.Label)
			}
			out = append(out, v.Label)
		}
		return out
	}
	if r := strings.Join(rows(), ","); !strings.Contains(r, "gre-plain") || !strings.Contains(r, "vxlan") || !strings.Contains(r, "tcp reverse") {
		t.Fatalf("rows: %s", r)
	}
	tok.Peer, NI.IPv6 = x4, true // a new tunnel that moves right after its test
	rows()
}

// A reverse tunnel moves on the exit server, whose config names the new address before the link is checked: only the
// answer without "pending" counts, and an exit server that went back is a failure here.
func TestIPv6Reverse(t *testing.T) {
	yml := "mode: client\ncarrier: tls\nreverse: true\npeer: " + x4 + ":443\nlisten: \":443\"\n"
	at, polls, works, known := h4, 0, true, true
	exit := func(cmd string, args map[string]any) (ScepterResult, error) {
		if cmd != "reverse.address" {
			return ScepterResult{}, errors.New(cmd)
		}
		if !known {
			return ScepterResult{Code: scepterCodeUnknownCmd}, nil
		}
		if ip, _ := args["ip"].(string); ip != "" {
			polls = 0
			if works {
				at = ip
			}
			return ScepterResult{Params: map[string]any{"ip": h4, "pending": true}}, nil
		}
		if polls++; polls < 3 {
			return ScepterResult{Params: map[string]any{"ip": h6, "pending": true}}, nil // tried, not decided
		}
		return ScepterResult{Params: map[string]any{"ip": at, "pending": false}}, nil
	}
	_, restarts := ip6Env(t, yml, exit)
	known = false
	if err := ipv6On("t", ""); err == nil || !strings.Contains(err.Error(), "5.0.2") || IPv6Of("t").Link {
		t.Fatalf("an older exit server: %v", err)
	}
	known, works = true, false
	if err := ipv6On("t", ""); err == nil || IPv6Of("t").Link || ymlOf("t") != yml {
		t.Fatalf("the exit server went back, and this side says: %v", err)
	}
	works = true
	if err := ipv6On("t", ""); err != nil || !IPv6Of("t").Link || PairHost("t") != x4 {
		t.Fatalf("on: %v", err)
	}
	if err := ipv6Off("t", ""); err != nil || at != h4 || ymlOf("t") != yml || *restarts != 0 {
		t.Fatalf("off: %v, the exit dials %s, %d restarts here", err, at, *restarts)
	}
	// auto-heal follows an exit server that went back to IPv4 by itself, and only then
	_ = ipv6On("t", "")
	if followReverse("t"); !IPv6Of("t").Link {
		t.Fatal("heal switched off a link that is on IPv6")
	}
	at = h4
	if followReverse("t"); IPv6Of("t").Link || IPv6Of("t").Note == "" || ymlOf("t") != yml {
		t.Fatalf("heal did not follow the exit server:\n%s", ymlOf("t"))
	}
}

// A switch killed during its carrier test leaves NAME.ip6 behind while the link never moved. Heal removes it, but not
// while a switch is running, and not from a tunnel that is on IPv6.
func TestHealForgetsAKilledSwitch(t *testing.T) {
	yml := "mode: client\ncarrier: icmp\npeer: " + x4 + "\n"
	ip6Env(t, yml, nil)
	ip6Test = func(n string) error {
		if healIPv6(true); runtime.GOOS == "linux" && !IPv6Of(n).Link { // the lock is a Linux one
			t.Error("heal ended a switch that is running")
		}
		if err := ipv6Cmd(n, "fallback", ""); runtime.GOOS == "linux" && err == nil {
			t.Error("two switches of one tunnel at once")
		}
		return nil
	}
	_ = ipv6On("t", "")
	setIP6Pair("t", x4, x6, "")
	if healIPv6(true); IPv6Of("t").Link || ymlOf("t") != yml {
		t.Fatalf("the switch still says IPv6:\n%s", ymlOf("t"))
	}
	_ = SetValue("t", "carrier", "tls")
	_ = SetValue("t", "peer", JoinHP(x6, "443"))
	setIP6Pair("t", x4, x6, "")
	if healIPv6(true); !IPv6Of("t").Link {
		t.Fatal("heal switched off a tunnel that is on IPv6")
	}
}

// The exit server's half: moved, checked, and back when no link comes up; the IPv4 address stays on record for auto-heal.
func TestReverseMove(t *testing.T) {
	yml := "mode: server\ncarrier: tls\nreverse: true\npeer: " + h4 + ":443\n"
	up, _ := ip6Env(t, yml, nil)
	oldSleep := timeSleep
	defer func() { timeSleep = oldSleep }()
	timeSleep = func(int) {}
	move := func(ip string) error { // a real move is its own process, and its lock ends with it
		P.Run = t.TempDir()
		return reverseMove("t", ip)
	}
	mark, back := filepath.Join(P.Conf, "t.raddr.moving"), filepath.Join(P.Conf, "t.raddr")
	os.WriteFile(mark, nil, 0o600)
	*up = false
	if err := move(h6); err == nil || ymlOf("t") != yml || fileExists(mark) || fileExists(back) {
		t.Fatalf("%v\n%s", err, ymlOf("t"))
	}
	*up = true
	if err := move(h6); err != nil || !strings.Contains(ymlOf("t"), "["+h6+"]:443") || strings.TrimSpace(mustRead(back)) != h4 {
		t.Fatalf("%v\n%s", err, ymlOf("t"))
	}
	if err := move(h4); err != nil || ymlOf("t") != yml || fileExists(back) {
		t.Fatalf("%v\n%s", err, ymlOf("t"))
	}
}

// Regression test: `wattun ipv6 NAME on --src-ip <local-v6>` must parse --src-ip into NI.SrcIP
// and must NOT treat <local-v6> as the exit server's remote IPv6 positional arg (posNI(args, 2)).
func TestIPv6CLIArgParsingWithSrcIP(t *testing.T) {
	t.Cleanup(niReset)
	const localV6 = "2001:db8:5::99"

	cases := []struct {
		name     string
		args     []string
		wantPos2 string
	}{
		{
			name:     "separate flag value",
			args:     []string{"ipv6", "t", "on", "--src-ip", localV6},
			wantPos2: "",
		},
		{
			name:     "equals flag value",
			args:     []string{"ipv6", "t", "on", "--src-ip=" + localV6},
			wantPos2: "",
		},
		{
			name:     "flag before positionals with explicit exit addr",
			args:     []string{"ipv6", "--src-ip", localV6, "t", "on", x6},
			wantPos2: x6,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ip6Env(t, "mode: client\ncarrier: tls\npeer: "+x4+":443\n", nil)
			if err := niParse(tc.args[1:]); err != nil {
				t.Fatalf("niParse(%v): %v", tc.args[1:], err)
			}
			if NI.SrcIP != localV6 {
				t.Fatalf("NI.SrcIP = %q, want %q", NI.SrcIP, localV6)
			}
			if got := posNI(tc.args, 0); got != "t" {
				t.Fatalf("posNI(0) = %q, want %q", got, "t")
			}
			if got := posNI(tc.args, 1); got != "on" {
				t.Fatalf("posNI(1) = %q, want %q", got, "on")
			}
			if got := posNI(tc.args, 2); got != tc.wantPos2 {
				t.Fatalf("posNI(2) = %q, want %q", got, tc.wantPos2)
			}
			if err := ipv6Cmd(posNI(tc.args, 0), posNI(tc.args, 1), posNI(tc.args, 2)); err != nil {
				t.Fatalf("ipv6Cmd: %v", err)
			}
			if got := Cfg("t", "peer"); got != "["+x6+"]:443" {
				t.Fatalf("peer = %q, want [%s]:443", got, x6)
			}
			if got := Cfg("t", "src-ip"); got != localV6 {
				t.Fatalf("src-ip = %q, want %q", got, localV6)
			}
		})
	}
}

// Regression test: if ip6Restart fails inside ipv6Off, peer and src-ip must be rolled back
// so the tunnel is not left in a split-brain state (yml on IPv4 while .ip6 still says IPv6).
func TestIPv6OffRestartErrorRollback(t *testing.T) {
	const localV6 = "2001:db8:5::99"
	yml := "mode: client\ncarrier: tls\npeer: [" + x6 + "]:443\nsrc-ip: " + localV6 + "\n"
	ip6Env(t, yml, nil)
	setIP6Pair("t", x4, x6, "")
	ip6Restart = func(string) error { return errors.New("systemctl restart failed") }

	if err := ipv6Off("t", ""); err == nil {
		t.Fatal("expected ipv6Off to fail when ip6Restart returns an error")
	}
	if got := Cfg("t", "peer"); got != "["+x6+"]:443" {
		t.Fatalf("peer not rolled back: got %q, want [%s]:443", got, x6)
	}
	if got := Cfg("t", "src-ip"); got != localV6 {
		t.Fatalf("src-ip not rolled back: got %q, want %q", got, localV6)
	}
	if !IPv6Of("t").Link {
		t.Fatal(".ip6 state should still indicate IPv6 after restart error rollback")
	}
}

// Regression test: ip6Tidy must ignore src-pool's peer-v4 and peer-v6 keys when deciding
// whether any tunnel leg still dials the switched IPv6 address.
func TestIPv6TidyIgnoresPeerV4V6(t *testing.T) {
	yml := "mode: client\ncarrier: tls\npeer: " + x4 + ":443\npeer-v4: " + x4 + ":443\npeer-v6: [" + x6 + "]:443\n"
	ip6Env(t, yml, nil)
	setIP6Pair("t", x4, x6, "")

	ip6Tidy("t")
	if v4, v6 := ip6Pair("t"); v4 != "" || v6 != "" {
		t.Fatalf("ip6Tidy failed to clean .ip6 when only peer-v6 held v6: pair=(%q,%q)", v4, v6)
	}

	// Carrier-specific peer-tls holding v6 must still preserve .ip6.
	yml2 := "mode: client\ncarrier: icmp+tls\npeer: " + x4 + "\npeer-tls: [" + x6 + "]:443\npeer-v6: [" + x6 + "]:443\n"
	ip6Env(t, yml2, nil)
	setIP6Pair("t", x4, x6, "")
	ip6Tidy("t")
	if _, v6 := ip6Pair("t"); v6 != x6 {
		t.Fatalf("ip6Tidy cleared .ip6 even though peer-tls still dials %s", x6)
	}
}

func TestGREPlainIPv6SourceAndRollback(t *testing.T) {
	oldNI, oldTunnel := NI, atTunnel
	defer func() { NI, atTunnel = oldNI, oldTunnel }()
	yml := "mode: client\ncarrier: gre-plain\npeer: " + x4 + "\nsrc-ip: " + h4 + "\n"
	up, _ := ip6Env(t, yml, nil)
	NI.SrcIP = h6
	*up = false
	if err := ipv6On("t", x6); err == nil || ymlOf("t") != yml || IPv6On("t") {
		t.Fatalf("failed move did not roll back: %v\n%s", err, ymlOf("t"))
	}
	*up = true
	if err := ipv6On("t", x6); err != nil {
		t.Fatal(err)
	}
	if Cfg("t", "src-ip") != h6 || Cfg("t", "peer") != x6 {
		t.Fatal(ymlOf("t"))
	}
	atTunnel, NI.SrcIP = "t", ""
	v := variant{Car: "gre-plain", Kind: "d", Peer: x6}
	if got := strings.Join(probeArgs(v), " "); got != "-src-ip "+h6 {
		t.Fatalf("probe flags %q", got)
	}
	v.Peer = x4
	if got := probeArgs(v); len(got) != 0 {
		t.Fatalf("IPv4 probe inherited IPv6 source %v", got)
	}
	if err := ipv6Off("t", ""); err != nil {
		t.Fatal(err)
	}
	if Cfg("t", "peer") != x4 || Cfg("t", "src-ip") != "" {
		t.Fatal(ymlOf("t"))
	}
}

func TestGREPlainDirectIPv6(t *testing.T) {
	if initial := iranYML(iranParams{Name: "t", Carrier: "gre-plain", Peer: x4, SrcIP: h6}); strings.Contains(initial, "src-ip:") {
		t.Fatalf("IPv4 bootstrap bound an IPv6 source: %s", initial)
	}
	yml := iranYML(iranParams{Name: "t", Carrier: "gre-plain", Peer: JoinHP(x6, "443"), SrcIP: h6})
	ip6Env(t, yml, nil)
	if !IPv6On("t") || tunnelIPs("t").PeerIP != x6 || Cfg("t", "peer") != x6 || Cfg("t", "src-ip") != h6 {
		t.Fatal(yml)
	}
	v := tunnelIPs("t")
	v.PeerIP = x4
	if err := ApplyFullTunnelIPConfig("t", v); err != nil {
		t.Fatal(err)
	}
	if Cfg("t", "peer") != x4 || Cfg("t", "src-ip") != "" {
		t.Fatal(ymlOf("t"))
	}
	for _, c := range []string{"gre", "gre-tcp-plain", "ipip", "gre-plain-rev", "gre:up"} {
		if carrierIPv6(c) {
			t.Errorf("%s unexpectedly supports IPv6", c)
		}
	}
}

func TestGREPlainIPv6PeerSelection(t *testing.T) {
	ip6Env(t, "mode: client\ncarrier: gre-plain\npeer: "+x6+"\n", nil)
	oldAddr, oldNI := atAddr, NI
	defer func() { atAddr, NI = oldAddr, oldNI }()
	for _, addr := range []string{x4, x6, "exit.example.org"} {
		atAddr = addr
		for _, enabled := range []bool{false, true} {
			NI.IPv6 = enabled
			if atCanDial("gre-plain") != (addr == x4 || addr == x6) {
				t.Fatalf("incorrect eligibility for %q with IPv6=%t", addr, NI.IPv6)
			}
		}
	}
	if addr := autoCreateAddr("t"); addr != x6 {
		t.Fatalf("auto address %q", addr)
	}
	raw := scepterCreatedToken("t", map[string]any{"carrier": "gre-plain", "key": "test", "listen_port": float64(8443)}, nil)
	tok, err := ReadToken(raw)
	if err != nil || tok.Peer != x6 {
		t.Fatalf("token peer %q, err %v", tok.Peer, err)
	}
}
