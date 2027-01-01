package mgr

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type switchMockClient struct {
	via   string
	calls []struct {
		cmd  string
		args map[string]any
	}
	fn func(via, cmd string, args map[string]any) (ScepterResult, error)
}

func (m *switchMockClient) Call(cmd string, args map[string]any) (ScepterResult, error) {
	cp := map[string]any{}
	for k, v := range args {
		cp[k] = v
	}
	m.calls = append(m.calls, struct {
		cmd  string
		args map[string]any
	}{cmd: cmd, args: cp})
	if cmd == "state.get" {
		return ScepterResult{Code: scepterCodeOK, Params: map[string]any{"state_seq": float64(5)}}, nil
	}
	return m.fn(m.via, cmd, args)
}

func switchTestEnv(t *testing.T, dialFn func(via, cmd string, args map[string]any) (ScepterResult, error)) map[string]*switchMockClient {
	t.Helper()
	InitColor(false, 8)
	oldP := P
	oldDial := scepterDial
	oldRestart := scepterRestartTunnel
	oldAlive := scepterWaitAlive
	oldWait := switchCarrierWait
	oldSysd := sysdRun
	oldOut, oldErr := Stdout, Stderr

	P.Conf = t.TempDir()
	P.Run = t.TempDir()
	Stdout, Stderr = &strings.Builder{}, &strings.Builder{}
	switchCarrierWait = 1
	sysdRun = func(args ...string) error { return nil }

	clients := map[string]*switchMockClient{}
	scepterDial = func(via string) (ScepterClient, error) {
		cl := clients[via]
		if cl == nil {
			cl = &switchMockClient{via: via, fn: dialFn}
			clients[via] = cl
		}
		return cl, nil
	}
	scepterRestartTunnel = func(string) error { return nil }
	scepterWaitAlive = func(string, int) bool { return true }

	t.Cleanup(func() {
		P = oldP
		scepterDial = oldDial
		scepterRestartTunnel = oldRestart
		scepterWaitAlive = oldAlive
		switchCarrierWait = oldWait
		sysdRun = oldSysd
		Stdout, Stderr = oldOut, oldErr
	})
	return clients
}

func writeSwitchYml(t *testing.T, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(P.Conf, name+".yml"), []byte(body), 0o600); err != nil {
		t.Fatalf("write %s.yml: %v", name, err)
	}
}

func TestSwitchCarrierHappyPath(t *testing.T) {
	clients := switchTestEnv(t, func(via, cmd string, args map[string]any) (ScepterResult, error) {
		if cmd == "carrier.change" {
			return ScepterResult{
				Code:   scepterCodeOK,
				Params: map[string]any{"carrier": "tls", "listen": float64(8443)},
			}, nil
		}
		return ScepterResult{Code: scepterCodeOK, Params: map[string]any{}}, nil
	})
	writeSwitchYml(t, "pair", "mode: client\ncarrier: udp\npeer: 198.51.100.9:4443\npairing: true\nlink: true\n")
	writeSwitchYml(t, "t", "mode: client\ncarrier: udp\npeer: 198.51.100.9:5000\npairing: true\n")
	twinMu.Lock()
	twins["t"] = "t"
	twinMu.Unlock()
	t.Cleanup(func() { resetTwin("t") })

	restarts := 0
	scepterRestartTunnel = func(string) error { restarts++; return nil }

	if err := SwitchCarrier("t", "tls", nil); err != nil {
		t.Fatalf("SwitchCarrier: %v", err)
	}
	if restarts != 1 {
		t.Fatalf("restarts = %d, want 1", restarts)
	}
	if got := Cfg("t", "carrier"); got != "tls" {
		t.Fatalf("carrier = %q, want tls", got)
	}
	if got := Cfg("t", "peer"); got != "198.51.100.9:8443" {
		t.Fatalf("peer = %q, want 198.51.100.9:8443", got)
	}
	if clients["pair"] == nil {
		t.Fatal("expected carrier.change to route via dedicated pairing link 'pair'")
	}
}

func TestSwitchCarrierRawIPStripsPortAndCleansStaleKeys(t *testing.T) {
	switchTestEnv(t, func(via, cmd string, args map[string]any) (ScepterResult, error) {
		if cmd == "carrier.change" {
			return ScepterResult{
				Code:   scepterCodeOK,
				Params: map[string]any{"carrier": "gre-plain", "listen": float64(0)},
			}, nil
		}
		return ScepterResult{Code: scepterCodeOK, Params: map[string]any{}}, nil
	})
	writeSwitchYml(t, "t", strings.Join([]string{
		"mode: client",
		"carrier: wss",
		"peer: 198.51.100.9:8443",
		"path: /old-path",
		"sni: cdn.example.com",
		"host: cdn.example.com",
		"udp-dns: true",
		"icmp-type: timestamp",
		"sessions: 4",
		"conns: 8",
		"pairing: true",
	}, "\n")+"\n")
	twinMu.Lock()
	twins["t"] = "t"
	twinMu.Unlock()
	t.Cleanup(func() { resetTwin("t") })

	if err := SwitchCarrier("t", "gre-plain", nil); err != nil {
		t.Fatalf("SwitchCarrier gre-plain: %v", err)
	}
	if got := Cfg("t", "carrier"); got != "gre-plain" {
		t.Fatalf("carrier = %q, want gre-plain", got)
	}
	if got := Cfg("t", "peer"); got != "198.51.100.9" {
		t.Fatalf("peer = %q, want bare IP 198.51.100.9", got)
	}
	for _, k := range []string{"path", "sni", "host", "udp-dns", "icmp-type", "sessions", "conns"} {
		if got := Cfg("t", k); got != "" {
			t.Errorf("stale key %s not cleared: got %q", k, got)
		}
	}
}

func TestSwitchCarrierIPv6AndRollback(t *testing.T) {
	t.Run("success clears src-ip swaps peer to v4 strips port and tidies ip6", func(t *testing.T) {
		switchTestEnv(t, func(via, cmd string, args map[string]any) (ScepterResult, error) {
			if cmd == "carrier.change" {
				return ScepterResult{
					Code:   scepterCodeOK,
					Params: map[string]any{"carrier": "gre", "listen": float64(0)},
				}, nil
			}
			return ScepterResult{Code: scepterCodeOK, Params: map[string]any{}}, nil
		})
		writeSwitchYml(t, "t", strings.Join([]string{
			"mode: client",
			"carrier: wss",
			"peer: [2001:db8:9::9]:8443",
			"src-ip: 2001:db8:5::1",
			"path: /api/abc",
			"sni: a.example.com",
			"host: a.example.com",
			"pairing: true",
		}, "\n")+"\n")
		setIP6Pair("t", "198.51.100.9", "2001:db8:9::9", "")
		twinMu.Lock()
		twins["t"] = "t"
		twinMu.Unlock()
		t.Cleanup(func() { resetTwin("t") })

		if err := SwitchCarrier("t", "gre", nil); err != nil {
			t.Fatalf("SwitchCarrier: %v", err)
		}
		if got := Cfg("t", "peer"); got != "198.51.100.9" {
			t.Fatalf("peer = %q, want 198.51.100.9", got)
		}
		if got := Cfg("t", "src-ip"); got != "" {
			t.Fatalf("src-ip = %q, want empty", got)
		}
		if v4, v6 := ip6Pair("t"); v4 != "" || v6 != "" {
			t.Fatalf(".ip6 file not tidied after switch to IPv4-only carrier: (%q,%q)", v4, v6)
		}
	})

	t.Run("rollback restores IPv6 src-ip peer stale keys and keeps ip6 file", func(t *testing.T) {
		var exitCarriers []string
		switchTestEnv(t, func(via, cmd string, args map[string]any) (ScepterResult, error) {
			if cmd == "carrier.change" {
				c, _ := args["carrier"].(string)
				exitCarriers = append(exitCarriers, c)
				return ScepterResult{
					Code:   scepterCodeOK,
					Params: map[string]any{"carrier": c, "listen": float64(0)},
				}, nil
			}
			return ScepterResult{Code: scepterCodeOK, Params: map[string]any{}}, nil
		})
		writeSwitchYml(t, "t", strings.Join([]string{
			"mode: client",
			"carrier: wss",
			"peer: [2001:db8:9::9]:8443",
			"src-ip: 2001:db8:5::1",
			"path: /api/abc",
			"sni: a.example.com",
			"host: a.example.com",
			"pairing: true",
		}, "\n")+"\n")
		setIP6Pair("t", "198.51.100.9", "2001:db8:9::9", "")
		twinMu.Lock()
		twins["t"] = "t"
		twinMu.Unlock()
		t.Cleanup(func() { resetTwin("t") })

		aliveCalls := 0
		scepterWaitAlive = func(string, int) bool {
			aliveCalls++
			return aliveCalls > 1 // fail on new carrier, pass after rollback
		}

		err := SwitchCarrier("t", "gre-plain", nil)
		if err == nil || !strings.Contains(err.Error(), "rolled back both ends to wss") {
			t.Fatalf("err = %v, want two-ended rollback error", err)
		}
		if len(exitCarriers) != 2 || exitCarriers[0] != "gre-plain" || exitCarriers[1] != "wss" {
			t.Fatalf("exit carrier.change sequence = %v, want [gre-plain wss]", exitCarriers)
		}
		for k, want := range map[string]string{
			"carrier": "wss",
			"peer":    "[2001:db8:9::9]:8443",
			"src-ip":  "2001:db8:5::1",
			"path":    "/api/abc",
			"sni":     "a.example.com",
			"host":    "a.example.com",
		} {
			if got := Cfg("t", k); got != want {
				t.Errorf("after rollback %s = %q, want %q", k, got, want)
			}
		}
		if _, v6 := ip6Pair("t"); v6 != "2001:db8:9::9" {
			t.Fatalf(".ip6 lost during rollback: v6=%q", v6)
		}
	})
}

func TestSwitchCarrierRejectsReverseAndBonded(t *testing.T) {
	rpcCalled := false
	switchTestEnv(t, func(via, cmd string, args map[string]any) (ScepterResult, error) {
		rpcCalled = true
		return ScepterResult{Code: scepterCodeOK}, nil
	})
	writeSwitchYml(t, "rev", "mode: client\ncarrier: tls\nreverse: true\npeer: 198.51.100.9:443\npairing: true\n")
	writeSwitchYml(t, "bond", "mode: client\ncarrier: tcp+udp\npeer: 198.51.100.9:443\npairing: true\n")

	if err := SwitchCarrier("rev", "tcp", nil); err == nil || !strings.Contains(strings.ToLower(err.Error()), "reverse") {
		t.Fatalf("reverse tunnel err = %v, want explicit reverse rejection", err)
	}
	if err := SwitchCarrier("bond", "tcp", nil); err == nil || !strings.Contains(strings.ToLower(err.Error()), "bonded") {
		t.Fatalf("bonded tunnel err = %v, want explicit bonded rejection", err)
	}
	if rpcCalled {
		t.Fatal("rejected reverse/bonded tunnel must not send any RPC")
	}
}

func TestSwitchCarrierRollbackOnRestartFailureAndDedupesRbVias(t *testing.T) {
	rbCallsByVia := map[string]int{}
	forwardDone := false
	switchTestEnv(t, func(via, cmd string, args map[string]any) (ScepterResult, error) {
		if cmd != "carrier.change" {
			return ScepterResult{Code: scepterCodeOK, Params: map[string]any{}}, nil
		}
		if !forwardDone {
			forwardDone = true
			return ScepterResult{
				Code:   scepterCodeOK,
				Params: map[string]any{"carrier": "tcp", "listen": float64(9443)},
			}, nil
		}
		rbCallsByVia[via]++
		if via == "pair" {
			return ScepterResult{}, errors.New("pair link down")
		}
		return ScepterResult{
			Code:   scepterCodeOK,
			Params: map[string]any{"carrier": "udp", "listen": float64(5000)},
		}, nil
	})
	writeSwitchYml(t, "pair", "mode: client\ncarrier: udp\npeer: 198.51.100.9:4443\npairing: true\nlink: true\n")
	writeSwitchYml(t, "t", "mode: client\ncarrier: udp\npeer: 198.51.100.9:5000\nudp-dns: true\npairing: true\n")
	twinMu.Lock()
	twins["t"] = "t"
	twinMu.Unlock()
	t.Cleanup(func() { resetTwin("t") })

	restartAttempt := 0
	scepterRestartTunnel = func(string) error {
		restartAttempt++
		if restartAttempt == 1 {
			return errors.New("systemd unit failed")
		}
		return nil
	}

	err := SwitchCarrier("t", "tcp", nil)
	if err == nil || !strings.Contains(err.Error(), "entry restart failed") || !strings.Contains(err.Error(), "rolled back both ends to udp") {
		t.Fatalf("err = %v", err)
	}
	if rbCallsByVia["pair"] != 1 {
		t.Fatalf("rollback tried activeVia 'pair' %d times, want 1 (must be deduplicated)", rbCallsByVia["pair"])
	}
	if rbCallsByVia["t"] != 1 {
		t.Fatalf("rollback fallback via 't' called %d times, want 1", rbCallsByVia["t"])
	}
	if Cfg("t", "carrier") != "udp" || Cfg("t", "peer") != "198.51.100.9:5000" || Cfg("t", "udp-dns") != "true" {
		t.Fatalf("entry not restored: carrier=%q peer=%q udp-dns=%q", Cfg("t", "carrier"), Cfg("t", "peer"), Cfg("t", "udp-dns"))
	}
}

func TestRunCommandSwitchCarrierDispatch(t *testing.T) {
	oldRun := P.Run
	P.Run = t.TempDir()
	t.Cleanup(func() { P.Run = oldRun })
	InitColor(false, 8)
	setTempConf(t)
	saveRegistry(t)

	if err := os.WriteFile(filepath.Join(P.Conf, "t.yml"), []byte("mode: client\ncarrier: udp\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var got []string
	Register("mgr_lock_job", func(args ...string) int { return 0 })
	Register("switch_carrier", func(args ...string) int {
		got = append([]string{}, args...)
		return 0
	})

	if rc := runCommand("switch-carrier", []string{"switch-carrier", "--yes", "t", "tls"}); rc != 0 {
		t.Fatalf("switch-carrier rc = %d, want 0", rc)
	}
	if len(got) != 2 || got[0] != "t" || got[1] != "tls" {
		t.Fatalf("switch_carrier args = %v, want [t tls]", got)
	}

	// Held job lock must refuse without calling switch_carrier.
	got = nil
	Register("mgr_lock_job", func(args ...string) int { return 1 })
	if rc := runCommand("switch-carrier", []string{"switch-carrier", "t", "tls"}); rc == 0 || len(got) != 0 {
		t.Fatalf("held lock: rc=%d got=%v", rc, got)
	}

	// Missing tunnel must fail NeedTunnel.
	Register("mgr_lock_job", func(args ...string) int { return 0 })
	if rc := runCommand("switch-carrier", []string{"switch-carrier", "missing", "tls"}); rc == 0 {
		t.Fatal("missing tunnel should fail NeedTunnel")
	}
}

func TestVScepterTagCustomSuffix(t *testing.T) {
	InitColor(false, 8)
	for _, s := range []string{"", "v5.0.2-custom.18", "5.0.2-custom.1", "v5.0.2-custom.999", "v3.6.0"} {
		if !vScepterTag(s) {
			t.Errorf("vScepterTag(%q) = false, want true", s)
		}
	}
	for _, s := range []string{"v5.0.2-custom.", "v5.0.2-custom.abc", "v5.0.2-custom.1234", "v5.0.2-custom.1.2", "3.6.0-beta", "v5.0.2-other.1"} {
		if vScepterTag(s) {
			t.Errorf("vScepterTag(%q) = true, want false", s)
		}
	}
}

func TestSwitchCarrierOfflineAuto(t *testing.T) {
	const plan = "d=gre,tls:8443,wss:9443;r=tls:24431"
	for _, tc := range []struct {
		name, plan, target, tokenHost, path           string
		deny, lostReply, timeout, alive, missingStats bool
		wantRestarts                                  string
	}{
		{name: "direct listener", plan: plan, target: "tls", wantRestarts: "tls"},
		{name: "saved path", plan: plan, target: "wss", wantRestarts: "wss"},
		{name: "link timeout restores entry", plan: plan, target: "tls", timeout: true, wantRestarts: "tls,gre"},
		{name: "working tunnel with broken pairing", plan: plan, target: "tls", alive: true},
		{name: "unknown health", plan: plan, target: "tls", missingStats: true},
		{name: "invalid path", plan: plan, target: "wss", path: "/bad\npeer: other"},
		{name: "implicit icmp", plan: plan, target: "icmp", wantRestarts: "icmp"},
		{name: "reverse only", plan: "d=gre;r=tls:24431", target: "tls"},
		{name: "no plan", target: "tls"},
		{name: "wrong exit", plan: plan, target: "tls", tokenHost: "198.51.100.10"},
		{name: "malformed plan", plan: "d", target: "tls"},
		{name: "invalid listener port", plan: "d=gre,tls:65536", target: "tls"},
		{name: "lost reply after write", plan: plan, target: "tls", lostReply: true},
		{name: "explicit refusal", plan: plan, target: "tls", deny: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			oldStats := p1Stats
			t.Cleanup(func() { p1Stats = oldStats })
			p1Stats = func(string) (map[string]any, error) {
				if tc.missingStats {
					return nil, errors.New("metrics unavailable")
				}
				return map[string]any{"alive": tc.alive}, nil
			}
			wantWrite := tc.deny || tc.lostReply
			wrote := false
			switchTestEnv(t, func(via, cmd string, args map[string]any) (ScepterResult, error) {
				if cmd == "carrier.change" {
					wrote = true
					if tc.lostReply {
						return ScepterResult{}, errors.New("connection lost after carrier.change")
					}
					return ScepterResult{Code: scepterCodeDenied, Params: map[string]any{"need": "manage"}}, nil
				}
				return ScepterResult{Code: scepterCodeOK}, nil
			})
			if !wantWrite {
				scepterDial = func(string) (ScepterClient, error) {
					return nil, errors.New("the exit server did not answer the pairing hello")
				}
			}
			const host = "198.51.100.9"
			writeSwitchYml(t, "t", "mode: client\ncarrier: gre\npeer: "+host+"\npairing: true\n")
			if tc.plan != "" {
				token := MakeToken("auto", orStr(tc.tokenHost, host), "kk", orStr(tc.path, "/api/saved"), "", "", "", "", tc.plan)
				if err := os.WriteFile(filepath.Join(P.Conf, "t.auto"), []byte(token+"\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var restarts []string
			scepterRestartTunnel = func(name string) error {
				restarts = append(restarts, Cfg(name, "carrier"))
				return nil
			}
			checked := false
			scepterWaitAlive = func(name string, secs int) bool {
				if Cfg(name, "carrier") == tc.target {
					checked = true
					return !tc.timeout
				}
				return true
			}
			err := SwitchCarrier("t", tc.target, nil)
			wantSuccess := tc.wantRestarts != "" && !tc.timeout
			if (err == nil) != wantSuccess {
				t.Fatalf("SwitchCarrier error = %v, want success = %v", err, wantSuccess)
			}
			if wrote != wantWrite {
				t.Errorf("exit write attempted = %v, want %v", wrote, wantWrite)
			}
			if got := strings.Join(restarts, ","); got != tc.wantRestarts {
				t.Errorf("restart sequence = %q, want %q", got, tc.wantRestarts)
			}
			if checked != (tc.wantRestarts != "") {
				t.Errorf("new link checked = %v, expected restart sequence %q", checked, tc.wantRestarts)
			}
			want := map[string]string{"carrier": "gre", "peer": host, "path": ""}
			if wantSuccess {
				want["carrier"], want["peer"] = tc.target, host+":8443"
				if tc.target == "icmp" {
					want["peer"] = host
				}
				if tc.target == "wss" {
					want["peer"], want["path"] = host+":9443", "/api/saved"
				}
			}
			for key, value := range want {
				if got := Cfg("t", key); got != value {
					t.Errorf("%s = %q, want %q", key, got, value)
				}
			}
		})
	}
}

func TestSwitchCarrierGREPlainKeepsIPv6(t *testing.T) {
	switchTestEnv(t, func(via, cmd string, args map[string]any) (ScepterResult, error) {
		return ScepterResult{Code: scepterCodeOK, Params: map[string]any{"carrier": "gre-plain", "listen": float64(0)}}, nil
	})
	writeSwitchYml(t, "t", "mode: client\ncarrier: wss\npeer: ["+x6+"]:8443\nsrc-ip: "+h6+"\npairing: true\n")
	setIP6Pair("t", x4, x6, "")
	twinMu.Lock()
	twins["t"] = "t"
	twinMu.Unlock()
	t.Cleanup(func() { resetTwin("t") })
	if err := SwitchCarrier("t", "gre-plain", nil); err != nil {
		t.Fatal(err)
	}
	if v4, v6 := ip6Pair("t"); v4 != x4 || v6 != x6 || Cfg("t", "peer") != x6 || Cfg("t", "src-ip") != h6 || Cfg("t", "carrier") != "gre-plain" {
		t.Fatalf("pair (%s,%s)\n%s", v4, v6, ymlOf("t"))
	}
}

func TestSwitchCarrierNativeGREPlainIPv6NoFallback(t *testing.T) {
	switchTestEnv(t, func(via, cmd string, args map[string]any) (ScepterResult, error) {
		t.Fatalf("unexpected exit call %s", cmd)
		return ScepterResult{}, nil
	})
	writeSwitchYml(t, "t", "mode: client\ncarrier: gre-plain\npeer: "+x6+"\npairing: true\n")
	for _, fallback := range []string{"", "2001:db8::bad"} {
		if fallback != "" {
			setIP6Pair("t", x4, fallback, "")
		}
		err := SwitchCarrier("t", "gre", nil)
		if err == nil || !strings.Contains(err.Error(), "IPv4 fallback") || Cfg("t", "carrier") != "gre-plain" || Cfg("t", "peer") != x6 {
			t.Fatalf("unexpected switch result %v: %s", err, ymlOf("t"))
		}
	}
}
