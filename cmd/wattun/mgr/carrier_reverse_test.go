package mgr

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

func reverseTestEnv(t *testing.T) (*fakeExit, Token, *[]string) {
	t.Helper()
	e := newFakeExit(t)
	// Do not cache this test's stub IP in the process-wide asynchronous lookup.
	hostIPOnce.Do(func() { t.Cleanup(func() { hostIPOnce = sync.Once{} }) })
	t.Setenv("PATH", t.TempDir()) // no host firewall, systemd or network helpers
	prevPreset, prevOnly, prevName, prevVia, prevSkip, prevTunnel := atPreset, atOnly, atRevName, atRevVia, atSkip, atTunnel
	prevOpen, prevClose, prevActive, prevBusy, prevIP, prevCtx := envFWOpen, envFWClose, p1IsActive, p2PortBusy, p2PublicIP, atContext
	t.Cleanup(func() {
		atPreset, atOnly, atRevName, atRevVia, atSkip, atTunnel = prevPreset, prevOnly, prevName, prevVia, prevSkip, prevTunnel
		envFWOpen, envFWClose, p1IsActive, p2PortBusy, p2PublicIP, atContext = prevOpen, prevClose, prevActive, prevBusy, prevIP, prevCtx
	})
	atPreset, atOnly, atRevName, atRevVia, atSkip, atTunnel = "reverse", nil, "", "", " tcp/r ", "Gaming"
	p1IsActive = func(string) bool { return true }
	p2PortBusy = func(int, string) bool { return false }
	p2PublicIP = func() string { return "192.0.2.4" }
	log := []string{}
	envFWOpen = func(specs ...string) { log = append(log, "open "+strings.Join(specs, ",")) }
	envFWClose = func(specs ...string) { log = append(log, "close "+strings.Join(specs, ",")) }
	scepterDial = func(via string) (ScepterClient, error) {
		if via != "Gaming" {
			t.Fatalf("wrong channel %s", via)
		}
		return fnScepterClient(func(cmd string, args map[string]any) (ScepterResult, error) {
			switch cmd {
			case "auto.reverse", "tunnel.restart", "tunnel.delete":
				log = append(log, cmd+" "+args["name"].(string))
			}
			return e.Call(cmd, args)
		}), nil
	}
	e.own = "Remote-r"
	e.tunnels[e.own] = true
	e.create = append(e.create, func(name string) (ScepterResult, error) {
		e.tunnels[name] = true
		return ScepterResult{Code: scepterCodeOK, Params: map[string]any{"name": name,
			"token": MakeToken("auto", "203.0.113.7", "fresh", "/fresh", "", "", "18999", "", "d=tcp:31000;r=udp:31001,tcp:31002")}}, nil
	})
	writeSwitchYml(t, "Gaming", "mode: client\npairing: true\ncarrier: tcp\nreverse: true\nlisten: \":23001\"\npeer: 203.0.113.7:23001\n")
	return e, Token{Carrier: "auto", Peer: "203.0.113.7", Key: "live", Auto: "d=tcp:23000;r=tcp:23001,udp:23002"}, &log
}

func TestCarrierReverseIsolation(t *testing.T) {
	e, live, log := reverseTestEnv(t)
	before := mustRead(filepath.Join(P.Conf, "Gaming.yml"))
	probe, cleanup, err := prepareCarrierReverse("Gaming", live, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	if len(e.made) != 1 || !strings.HasPrefix(e.made[0], "Remote-auto") || probe.Key != "fresh" || probe.Path != "/fresh" ||
		planPort(planPart(probe.Auto, "r"), "tcp") != "31002" || atSkip != "" || atSkipReverseKeys("Gaming") != "" {
		t.Fatalf("wrong isolation: %v %v %q", e.made, probe, atSkip)
	}
	n := e.made[0]
	atKickReverse(probe, false) // the confirmation pass must use the same exit
	cleanup()
	cleanup()
	if !slices.Equal(*log, []string{"open 31001/udp,31002/tcp", "auto.reverse " + n, "auto.reverse " + n, "close 31001/udp,31002/tcp", "tunnel.delete " + n}) {
		t.Fatalf("lifecycle %v", *log)
	}
	if atRevVia != "" || atRevName != "" || atSkip != " tcp/r " || len(exitTests("Gaming")) != 0 ||
		!e.tunnels[e.own] || before != mustRead(filepath.Join(P.Conf, "Gaming.yml")) || fileExists(filepath.Join(P.Conf, "Gaming.auto")) {
		t.Fatal("live config, target or cleanup journal changed")
	}
}

func TestCarrierReverseFixedAndCustom(t *testing.T) {
	e, _, log := reverseTestEnv(t)
	op, err := acquireTest("Gaming", "manual-test")
	if err != nil {
		t.Fatal(err)
	}
	defer bindTestOperation(op)()
	f, err := fixedTestOpen("Gaming")
	if err != nil {
		t.Fatal(err)
	}
	defer f.close()
	if atRevName != f.newTwin || atSkipReverseKeys("Gaming") != "" {
		t.Fatal("fixed test would target the live companion")
	}
	atPreset, atOnly = "custom", []string{"tcp/d", "udp/r"}
	_, cleanup, err := prepareCarrierReverse("Gaming", f.tok, f)
	if err != nil {
		t.Fatal(err)
	}
	cleanup()
	if !slices.Equal(*log, []string{"open 31001/udp", "auto.reverse " + f.newTwin, "close 31001/udp"}) ||
		len(e.made) != 1 || !e.tunnels[f.newTwin] || len(exitTests("Gaming")) != 1 {
		t.Fatalf("caller must retain ownership of fixed exit: %v %v", e.made, *log)
	}
}

func TestCarrierReverseBypass(t *testing.T) {
	e, tok, log := reverseTestEnv(t)
	atOnly = []string{"tcp/d", "wss/c"}
	for _, preset := range []string{"direct", "custom", "extended", "fast", "anti", "reverse"} {
		atPreset = preset
		if preset == "reverse" {
			if err := SetValue("Gaming", "pairing", "false"); err != nil {
				t.Fatal(err)
			}
		}
		got, cleanup, err := prepareCarrierReverse("Gaming", tok, nil)
		if err != nil || got.Key != tok.Key || got.Auto != tok.Auto {
			t.Fatalf("%s: %v %v", preset, got, err)
		}
		cleanup()
	}
	if len(e.made) != 0 || len(*log) != 0 {
		t.Fatalf("unnecessary work %v %v", e.made, *log)
	}
}

func TestCarrierReverseCancellation(t *testing.T) {
	for _, stage := range []string{"before", "rate", "firewall"} {
		t.Run(stage, func(t *testing.T) {
			e, tok, log := reverseTestEnv(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			atContext = ctx
			switch stage {
			case "before":
				cancel()
			case "rate":
				old := timeSleep
				t.Cleanup(func() { timeSleep = old })
				timeSleep = func(int) { cancel() }
				e.create[0] = func(string) (ScepterResult, error) {
					return ScepterResult{Code: scepterCodeRate, Params: map[string]any{"resource": "create"}}, nil
				}
			case "firewall":
				open := envFWOpen
				envFWOpen = func(ss ...string) { open(ss...); cancel() }
			}
			_, cleanup, err := prepareCarrierReverse("Gaming", tok, nil)
			cleanup()
			if !errors.Is(err, errTestCancelled) || len(exitTests("Gaming")) != 0 || atRevVia != "" || atSkip != " tcp/r " {
				t.Fatalf("err=%v, target=%s, log=%v", err, atRevVia, *log)
			}
			if stage == "firewall" {
				if !slices.Equal(*log, []string{"open 31001/udp,31002/tcp", "close 31001/udp,31002/tcp", "tunnel.delete " + e.made[0]}) {
					t.Fatal(*log)
				}
			} else if len(*log) != 0 || stage == "before" && len(e.made) > 0 || stage == "rate" && len(e.made) != 1 {
				t.Fatalf("%v %v", e.made, *log)
			}
		})
	}
}

func TestCarrierReversePortConflicts(t *testing.T) {
	e, live, log := reverseTestEnv(t)
	for _, plan := range []string{"tcp:23001", "tls:23002", "tcp:53", "tcp:99999", "udp:31001,tcp:31001", "bogus:31001", "tcp:00222", "tcp:1/udp"} {
		if _, err := reverseProbePorts(Token{Auto: "d=tcp:21000;r=" + plan}, live); err == nil {
			t.Errorf("accepted %q", plan)
		}
	}
	p2PortBusy = func(p int, proto string) bool { return p == 31002 && proto == "tcp" }
	_, cleanup, err := prepareCarrierReverse("Gaming", live, nil)
	cleanup()
	if err == nil || len(e.made) != 1 || !slices.Equal(*log, []string{"tunnel.delete " + e.made[0]}) {
		t.Fatalf("err %v log %v", err, *log)
	}
}

func TestCarrierReverseNeverMeasuresBondAsLeg(t *testing.T) {
	_, tok, log := reverseTestEnv(t)
	if got := atSkipReverseKeys("Gaming"); got != " tcp/r " {
		t.Fatalf("single skip: %q", got)
	}
	for _, car := range []string{"tcp+tls", "tcp:up+tls:down"} {
		if err := SetValue("Gaming", "carrier", car); err != nil {
			t.Fatal(err)
		}
		if got := atSkipReverseKeys("Gaming"); got != "" {
			t.Errorf("bond would be measured as %q", got)
		}
		atKickReverse(tok, false)
	}
	if len(*log) != 0 {
		t.Fatalf("kicked active route: %v", *log)
	}
}

func TestCompanionSameIPNewPlan(t *testing.T) {
	reverseTestEnv(t)
	name := "Remote"
	writeSwitchYml(t, name, "mode: server\ncarrier: tcp\n")
	setPlan := func(plan string) {
		t.Helper()
		token := MakeToken("auto", "203.0.113.7", "k", "/fresh", "", "", "", "", "d=tcp:23000;r="+plan)
		if err := os.WriteFile(filepath.Join(P.Conf, name+".token"), []byte(token), 0600); err != nil {
			t.Fatal(err)
		}
		if err := companionCreate(name, "192.0.2.4", true); err != nil {
			t.Fatal(err)
		}
	}
	setPlan("tcp:23001,udp:23002")
	if err := SetValue(name+"-r", "peer-tcp", "192.0.2.4:23001,192.0.2.5:23001"); err != nil {
		t.Fatal(err)
	}
	setPlan("tcp:23001,udp:23002")
	if !strings.Contains(Cfg(name+"-r", "peer-tcp"), ",") {
		t.Fatal("unchanged source pool lost")
	}
	setPlan("tcp:31001,udp:31002")
	if Cfg(name+"-r", "peer-tcp") != "192.0.2.4:31001" || Cfg(name+"-r", "peer-udp") != "192.0.2.4:31002" {
		t.Fatal("stale ports")
	}
	setPlan("icmp,tls:31003")
	if Cfg(name+"-r", "carrier") != "icmp+tls" || Cfg(name+"-r", "peer-udp") != "" || Cfg(name+"-r", "peer-tls") != "192.0.2.4:31003" {
		t.Fatal("stale carrier list")
	}
}

func TestCarrierReverseMixedReport(t *testing.T) {
	e, live, log := reverseTestEnv(t)
	prevNI, prevSpawn, prevVer, prevAV, prevAR, prevTok := NI, envSpawnClient, engineVer, av, ar, avTok
	t.Cleanup(func() {
		NI, envSpawnClient, engineVer, av, ar, avTok = prevNI, prevSpawn, prevVer, prevAV, prevAR, prevTok
	})
	NI = niOpts{Test: "custom", ReportMode: "quick"}
	atOnly = []string{"tcp/d", "tcp/r"}
	engineVer = func() string { return "5.0.2" }
	token := MakeToken("auto", live.Peer, live.Key, "/original", "", "", "", "", live.Auto)
	tokenFile := filepath.Join(P.Conf, "Gaming.auto")
	if err := os.WriteFile(tokenFile, []byte(token), 0600); err != nil {
		t.Fatal(err)
	}
	var paths, probes []string
	envSpawnClient = func(args []string, _ string) (clientProc, error) {
		arg := func(key string) string {
			if i := slices.Index(args, key); i >= 0 && i+1 < len(args) {
				return args[i+1]
			}
			return ""
		}
		key := arg("-key-file")
		paths = append(paths, key)
		probes = append(probes, strings.TrimSpace(mustRead(key))+" "+arg("-peer")+" "+arg("-listen"))
		return nil, errors.New("simulated probe failure")
	}
	if err := autoTestCmd("Gaming"); err == nil {
		t.Fatal("all probes failed")
	}
	if !slices.Equal(probes, []string{"live 203.0.113.7:23000 ", "fresh 203.0.113.7:31002 :31002"}) {
		t.Fatalf("got probes %v, lifecycle %v, output %v", probes, *log, Stdout)
	}
	for _, path := range paths {
		if fileExists(path) {
			t.Fatalf("probe key not removed: %s", path)
		}
	}
	if avTok.Key != live.Key || len(e.made) != 1 || !slices.Equal(e.made, e.deleted) || mustRead(tokenFile) != token || strings.Contains(mustRead(filepath.Join(P.Conf, "Gaming.atres")), "31002") {
		t.Fatalf("temporary exit or port persisted: %v", *log)
	}
}

func TestCarrierReverseCompanionRefusal(t *testing.T) {
	e, tok, log := reverseTestEnv(t)
	dial := scepterDial
	scepterDial = func(via string) (ScepterClient, error) {
		cl, err := dial(via)
		return fnScepterClient(func(cmd string, args map[string]any) (ScepterResult, error) {
			if cmd == "auto.reverse" {
				return ScepterResult{Code: scepterCodeBad}, nil
			}
			return cl.Call(cmd, args)
		}), err
	}
	_, cleanup, err := prepareCarrierReverse("Gaming", tok, nil)
	cleanup()
	if err == nil || len(e.made) != 1 || !slices.Equal(*log, []string{"open 31001/udp,31002/tcp", "close 31001/udp,31002/tcp", "tunnel.delete " + e.made[0]}) {
		t.Fatalf("refusal must unwind setup: %v %v", err, *log)
	}
}

func TestCarrierReverseExistingFirewallRules(t *testing.T) {
	t.Run("ufw", func(t *testing.T) {
		_, _, log := reverseTestEnv(t)
		script := "#!/bin/sh\ncase \"$*\" in\nstatus) echo 'Status: active';;\n'show added') echo 'ufw allow 31001/udp';;\n*) exit 7;;\nesac\n"
		if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), "ufw"), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		cleanup, err := openReverseProbePorts([]string{"31001/udp"})
		cleanup()
		if err != nil || len(*log) != 0 {
			t.Fatalf("%v %v", err, *log)
		}
	})
	t.Run("firewalld partial failure", func(t *testing.T) {
		reverseTestEnv(t)
		log := filepath.Join(t.TempDir(), "commands")
		t.Setenv("FIREWALL_LOG", log)
		script := `#!/bin/sh
case "$1" in
--state|--query-port=31001/udp) exit 0;;
--query-port=*) exit 1;;
--add-port=31003/tcp) exit 7;;
*) echo "$*" >>"$FIREWALL_LOG";;
esac
`
		if err := os.WriteFile(filepath.Join(os.Getenv("PATH"), "firewall-cmd"), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		cleanup, err := openReverseProbePorts([]string{"31001/udp", "31002/tcp", "31003/tcp"})
		cleanup()
		if err == nil || mustRead(log) != "--add-port=31002/tcp --timeout=30m\n--remove-port=31002/tcp\n" {
			t.Fatalf("%v %q", err, mustRead(log))
		}
	})
}
