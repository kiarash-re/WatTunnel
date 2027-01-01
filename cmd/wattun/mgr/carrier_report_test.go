package mgr

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReportRetainsScreening(t *testing.T) {
	old := result{OK: true, State: "working", Down: 12, Up: 3}
	for _, next := range []result{{State: "error", Why: "port busy"}, {State: "unreachable"}, {OK: true, State: "partial", Down: 3}} {
		r := reportMerge(old, next)
		if !r.OK || r.Down != 12 || r.Up != 3 || r.State != "unstable" {
			t.Fatalf("lost prior result: %+v", r)
		}
	}
	if reportMerge(old, result{State: "skipped"}) != old {
		t.Fatal("skipping confirmation changed result")
	}
	row := reportRow(variant{Label: "tls"}, result{State: "error", Why: "could not start|bad\nATROW=ok"})
	if strings.Count(row, "|") != 3 || strings.Contains(row, "\n") {
		t.Fatal(row)
	}
}

func TestReportRanking(t *testing.T) {
	vs := []variant{{Car: "tls"}, {Car: "udp"}, {Car: "tcp"}, {Car: "ws"}}
	rs := []result{{OK: true, State: "working", Down: 30, Up: 1, RTT: 130, Jitter: 10}, {OK: true, State: "working", Down: 10, Up: 25, RTT: 25}, {OK: true, State: "partial", Down: 200}, {State: "error"}}
	for policy, want := range map[string]int{"balanced": 1, "download": 0, "upload": 1, "gaming": 1, "stability": 1, "bond": 1} {
		order := reportRank(vs, rs, policy)
		if len(order) != 3 || order[0] != want || order[2] != 2 {
			t.Errorf("%s: %v", policy, order)
		}
	}
}

func TestReportProbeStartAndCancel(t *testing.T) {
	old := envSpawnClient
	defer func() { envSpawnClient = old }()
	envSpawnClient = func([]string, string) (clientProc, error) { return nil, errors.New("missing binary") }
	p := reportProbe{log: filepath.Join(t.TempDir(), "probe.log"), wait: time.Second}
	r := p.run(context.Background(), 0)
	if r.State != "error" || !strings.Contains(r.Why, "missing binary") {
		t.Fatal(r)
	}
	k := &killCount{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	envSpawnClient = func([]string, string) (clientProc, error) { cancel(); return k, nil }
	if r = p.run(ctx, 0); r.State != "skipped" || k.n.Load() != 1 {
		t.Fatalf("%+v kills %d", r, k.n.Load())
	}
}

func TestReportOnlyEndToEnd(t *testing.T) {
	switchTestEnv(t, nil)
	prevNI, prevInteractive, prevTTY, prevPreset := NI, NonInteractive, IsTTY, atPreset
	prevSpawn, prevPort, prevVer := envSpawnClient, envFreeMetricsPort, engineVer
	prevAV, prevAR, prevAVTok := av, ar, avTok
	defer func() {
		NI, NonInteractive, IsTTY, atPreset = prevNI, prevInteractive, prevTTY, prevPreset
		envSpawnClient, envFreeMetricsPort, engineVer = prevSpawn, prevPort, prevVer
		av, ar, avTok = prevAV, prevAR, prevAVTok
	}()
	NonInteractive, IsTTY = true, false
	NI = niOpts{Test: "direct", ReportMode: "full", RankPolicy: "download", Pick: "best"}
	yaml := "mode: client\ncarrier: udp\npeer: 192.0.2.3:8000\n"
	writeSwitchYml(t, "check", yaml)
	tok := MakeToken("auto", "192.0.2.3", "test-key", "", "", "", "", "", "d=tls:443;r=")
	if err := os.WriteFile(filepath.Join(P.Conf, "check.auto"), []byte(tok), 0600); err != nil {
		t.Fatal(err)
	}
	mp := reportTestPort(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stats" {
			fmt.Fprint(w, `{"alive":true,"quick_test_kib":64,"srtt_ms":20}`)
			return
		}
		fmt.Fprint(w, `{"ok":true,"bytes":65536,"mb_per_s":4}`)
	})
	envFreeMetricsPort = func() int { return mp }
	engineVer = func() string { return "5.0.2" }
	k := &killCount{}
	envSpawnClient = func(args []string, log string) (clientProc, error) {
		if !strings.Contains(strings.Join(args, " "), "-carrier tls ") {
			return nil, errors.New("unexpected carrier")
		}
		return k, nil
	}
	if err := autoTestCmd("check"); err != nil {
		t.Fatalf("%v: %v", err, Stdout)
	}
	_, _, rows, mode, policy := CarrierResults("check")
	if mode != "full" || policy != "download" || k.n.Load() != 3 || !strings.Contains(strings.Join(rows, "\n"), "ok|tls|") || strings.Count(strings.Join(rows, "\n"), "ok|tls|") != 1 {
		t.Fatalf("rows %v, %s %s, kills=%d, output=%v", rows, mode, policy, k.n.Load(), Stdout)
	}
	if mustRead(filepath.Join(P.Conf, "check.yml")) != yaml || strings.Contains(fmt.Sprint(Stdout), "ATPICK=") {
		t.Fatal("report changed live selection")
	}
}

func TestReportFlagScope(t *testing.T) {
	for _, cmd := range []string{"auto-retest", "bond-retest", "iran"} {
		if validateReportCommand([]string{cmd, "demo", "--report-mode", "quick"}) == nil {
			t.Errorf("%s would switch", cmd)
		}
	}
	if validateReportCommand([]string{"auto-test", "demo", "--report-mode", "full"}) != nil {
		t.Fatal("valid report rejected")
	}
}
func TestQuickOnOlderEngine(t *testing.T) {
	mp := reportTestPort(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/stats" {
			t.Error("legacy engine received transfer request")
		}
		fmt.Fprint(w, `{"alive":true}`)
	})
	r := reportMeasure(t.Context(), mp, 0)
	if !r.OK || r.State != "connected" || r.Why == "" {
		t.Fatal(r)
	}
}
func TestReportApplyKeepsPoolHosts(t *testing.T) {
	switchTestEnv(t, nil)
	oldQ, oldV, oldE := atQuiet, atVerify, engineVer
	defer func() { atQuiet, atVerify, engineVer = oldQ, oldV, oldE }()
	atQuiet, atVerify, engineVer = true, false, func() string { return "9.9.9" }
	writeSwitchYml(t, "p", "mode: client\ncarrier: udp\npeer: 192.0.2.1:8000\npeer-v4: 192.0.2.1:8000\npeer-v6: [2001:db8::1]:8000\npeer-pool: 192.0.2.1:8000,[2001:db8::1]:8000\npeer-pool-mode: adaptive\npeer-udp: 192.0.2.1:8000\n")
	if err := autoApply("p", atChoice{Carrier: "tls", Peer: "192.0.2.1:443"}, nil); err != nil {
		t.Fatal(err)
	}
	if Cfg("p", "peer-pool-mode") != "adaptive" || Cfg("p", "peer-pool") != "192.0.2.1,2001:db8::1" || Cfg("p", "peer-v6") != "2001:db8::1" || Cfg("p", "peer-udp") != "" {
		t.Fatal(mustRead(filepath.Join(P.Conf, "p.yml")))
	}
}

func TestReportReverseRoutes(t *testing.T) {
	rows := []variant{{Kind: "d", Car: "udp"}, {Kind: "r", Car: "icmp"}, {Kind: "r", Car: "tls", Label: "tls reverse"}}
	got := reportReverseRoutes(rows, []string{"192.0.2.1", "2001:db8::1"}, true)
	if len(got) != 4 || got[0] != rows[0] || got[1] != rows[1] || got[2].Src != "192.0.2.1" || got[3].Src != "2001:db8::1" || got[2].Label == got[3].Label {
		t.Fatal(got)
	}
}

func TestReportPoolRetry(t *testing.T) {
	routeTestConfig(t, "src-pool: 192.0.2.1,192.0.2.2,192.0.2.3\n")
	base := []variant{{Car: "tls", Kind: "d", Label: "tls", Peer: "198.51.100.1:443"}}
	first := carrierRoutes("entry", base, false)
	routes := reportAlternatives("entry", base, first)[0]
	if len(routes) != 2 || routes[0].Src != "192.0.2.2" || routes[1].Src != "192.0.2.3" || routes[0].Label != "tls" {
		t.Fatal(routes)
	}
}

func TestReportParallelClients(t *testing.T) {
	switchTestEnv(t, nil)
	prevAV, prevAR, prevSpawn, prevPort, prevKey := av, ar, envSpawnClient, envFreeMetricsPort, atKeyFile
	defer func() {
		av, ar, envSpawnClient, envFreeMetricsPort, atKeyFile = prevAV, prevAR, prevSpawn, prevPort, prevKey
	}()
	atKeyFile = filepath.Join(t.TempDir(), "key")
	av = nil
	for _, c := range []string{"tcp", "tls", "ws", "h2"} {
		av = append(av, variant{Car: c, Label: c, Kind: "d", Peer: "192.0.2.9:443"})
	}
	ar = make([]result, len(av))
	envFreeMetricsPort = func() int { return 19752 }
	started := make(chan []string, 4)
	ready := make(chan struct{})
	envSpawnClient = func(args []string, _ string) (clientProc, error) {
		started <- args
		select {
		case <-ready:
		case <-time.After(4 * time.Second):
			t.Error("expected parallel launches")
		}
		return nil, errors.New("mock launch")
	}
	done := make(chan struct{})
	go func() { reportPlan{}.batch([]int{0, 1, 2, 3}, 0); close(done) }()
	used := map[string]bool{}
	for range 4 {
		select {
		case args := <-started:
			for i, key := range args {
				if key == "-map" || key == "-metrics" {
					v := args[i+1]
					if used[v] {
						t.Errorf("collision on %s", v)
					}
					used[v] = true
				}
			}
		case <-time.After(5 * time.Second):
			t.Error("missing launch")
		}
	}
	close(ready)
	<-done
	for _, r := range ar {
		if r.State != "error" || !strings.Contains(r.Why, "mock launch") {
			t.Error(r)
		}
	}
}
