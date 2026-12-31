package mgr

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestBondPure(t *testing.T) {
	for in, want := range map[string]string{"OFF": "off", "hourly": "1h", "360m": "6h", "daily": "daily-offpeak", "5m": ""} {
		if got := bondRetestOK(in); got != want {
			t.Errorf("bondRetestOK(%q) = %q", in, got)
		}
	}
	if got := bondRetestTimer("30m"); got != "OnBootSec=5min\nOnUnitActiveSec=30min\nRandomizedDelaySec=60\nPersistent=true\n" {
		t.Errorf("timer 30m: %q", got)
	}
	// failures outside the bond are kept; an old failure this run did not test stays queued
	if got := bondFailNext("grpc,wss", "tcp+tls", "tcp tls udp wss", "udp wss"); got != "udp,wss,grpc" {
		t.Errorf("bondFailNext = %q", got)
	}
	if !bondWorth(5, 0) || bondWorth(0, 10) || bondWorth(0.5, 10) || !bondWorth(1, 10) {
		t.Error("bondWorth: 10 % of the best leg, or any when no leg works")
	}
	if bondBudgetFit(9, 20) != 9 || bondBudgetFit(30, 20) != 10 || bondBudgetFit(5, 1) != 1 {
		t.Error("bondBudgetFit")
	}
	got := bondCandidatesPlan("tcp+tls", "tcp:443,tls:8443,wss:2053,sit:,udp:x,grpc:2083", "1.2.3.4", "cdn.example")
	want := [][2]string{{"icmp", "1.2.3.4"}, {"wss", "cdn.example:2053"}, {"grpc", "cdn.example:2083"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("bondCandidatesPlan = %v", got)
	}
}

func TestBondAddReverseSrcPool(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(map[bool]string{false: "current", true: "legacy"}[legacy], func(t *testing.T) {
			_, cl, _ := bondRevSetup(t, "tls")
			bondAliveWait = 0
			p2PublicIP = func() string { t.Fatal("configured pool should not need public IP discovery"); return "" }
			if err := SetValue("ir", "src-pool", "2001:db8::4,192.0.2.9"); err != nil {
				t.Fatal(err)
			}
			if err := SetValue("ir", "src-pool-mode", "balanced"); err != nil {
				t.Fatal(err)
			}
			if legacy {
				rejected := ScepterResult{Code: scepterCodeBad, Params: map[string]any{"key": "peer-mode", "why": "unknown config key"}}
				cl.byCmd["tunnel.edit"] = append([]scriptAns{{r: rejected}}, cl.byCmd["tunnel.edit"]...)
			}
			if err := bondAddReverse("ir", "h2c", func(string) {}); err == nil {
				t.Fatal("expected test leg to time out")
			}
			edits := cl.cmds["tunnel.edit"]
			want := map[string]string{"carrier": "tls+h2c-rev", "peer-h2c-rev": "[2001:db8::4]:31777,192.0.2.9:31777", "peer-mode": "balanced"}
			if len(edits) < 2 || !reflect.DeepEqual(edits[0]["set"], want) {
				t.Fatalf("add edit: %v", edits)
			}
			drop := []string{"peer-h2c-rev", "peer-mode"}
			if legacy {
				delete(want, "peer-mode")
				if len(edits) != 3 || !reflect.DeepEqual(edits[1]["set"], want) {
					t.Fatalf("legacy retry: %v", edits)
				}
				drop = drop[:1]
			}
			if undo := edits[len(edits)-1]; !reflect.DeepEqual(undo["drop"], drop) {
				t.Fatalf("undo: %v", undo)
			}
		})
	}
}

func TestBondAddReverseFullReverseTunnel(t *testing.T) {
	dir, cl, restarts := bondRevSetup(t, "grpc")
	oldActive, oldStats := p1IsActive, p1Stats
	t.Cleanup(func() { p1IsActive, p1Stats = oldActive, oldStats })
	p1IsActive = func(string) bool { return true }
	p1Stats = func(string) (map[string]any, error) {
		return map[string]any{
			"alive": true,
			"carriers": []any{
				map[string]any{"name": "grpc", "alive": true},
				map[string]any{"name": "tls", "alive": true},
			},
		}, nil
	}
	bondAliveWait = 200 * time.Millisecond
	p2PublicIP = func() string { t.Fatal("configured pool should not need public IP discovery"); return "" }

	for k, v := range map[string]string{
		"reverse":       "true",
		"listen":        `":4443"`,
		"src-pool":      "2001:db8::4,192.0.2.9",
		"src-pool-mode": "active-backup",
	} {
		if err := SetValue("ir", k, v); err != nil {
			t.Fatal(err)
		}
	}

	if err := bondAddReverse("ir", "tls", func(string) {}); err != nil {
		t.Fatalf("bondAddReverse full-reverse: %v", err)
	}

	edits := cl.cmds["tunnel.edit"]
	want := map[string]string{
		"carrier":   "grpc+tls",
		"peer-tls":  "192.0.2.9:31777,[2001:db8::4]:31777",
		"peer-mode": "active-backup",
	}
	if len(edits) != 1 || !reflect.DeepEqual(edits[0]["set"], want) {
		t.Fatalf("exit edits = %v, want 1 edit with set=%v", edits, want)
	}
	if got := Cfg("ir", "carrier"); got != "grpc+tls" {
		t.Errorf("local carrier = %q, want grpc+tls", got)
	}
	if got := Cfg("ir", "listen-tls"); got != ":31777" {
		t.Errorf("local listen-tls = %q, want :31777", got)
	}
	if got := Cfg("ir", "listen"); got != ":4443" {
		t.Errorf("local listen = %q, want :4443", got)
	}
	if *restarts != 1 {
		t.Errorf("restarts = %d, want 1", *restarts)
	}
	if y := mustRead(filepath.Join(dir, "ir.yml")); !strings.Contains(y, "listen-tls:") {
		t.Errorf("missing listen-tls in ir.yml:\n%s", y)
	}
}

func TestBondAddReverseFullReverseRollback(t *testing.T) {
	dir, cl, restarts := bondRevSetup(t, "grpc")
	oldActive := p1IsActive
	t.Cleanup(func() { p1IsActive = oldActive })
	p1IsActive = func(string) bool { return false }
	bondAliveWait = 50 * time.Millisecond
	p2PublicIP = func() string { t.Fatal("configured pool should not need public IP discovery"); return "" }

	for k, v := range map[string]string{
		"reverse":       "true",
		"listen":        `":4443"`,
		"src-pool":      "2001:db8::4,192.0.2.9",
		"src-pool-mode": "active-backup",
	} {
		if err := SetValue("ir", k, v); err != nil {
			t.Fatal(err)
		}
	}

	err := bondAddReverse("ir", "tls", func(string) {})
	if err == nil || !strings.Contains(err.Error(), "Both servers are put back") {
		t.Fatalf("err = %v, want rollback message", err)
	}

	edits := cl.cmds["tunnel.edit"]
	if len(edits) != 2 {
		t.Fatalf("tunnel.edit calls = %d (%v), want 2 (add then undo)", len(edits), edits)
	}
	wantAdd := map[string]string{
		"carrier":   "grpc+tls",
		"peer-tls":  "192.0.2.9:31777,[2001:db8::4]:31777",
		"peer-mode": "active-backup",
	}
	if !reflect.DeepEqual(edits[0]["set"], wantAdd) {
		t.Fatalf("add edit = %v, want %v", edits[0]["set"], wantAdd)
	}
	if !reflect.DeepEqual(edits[1]["set"], map[string]string{"carrier": "grpc"}) {
		t.Fatalf("undo set = %v, want carrier=grpc", edits[1]["set"])
	}
	// Full-reverse tunnel still has reverse leg(s), so peer-mode must be kept.
	if !reflect.DeepEqual(edits[1]["drop"], []string{"peer-tls"}) {
		t.Fatalf("undo drop = %v, want [peer-tls]", edits[1]["drop"])
	}
	y := mustRead(filepath.Join(dir, "ir.yml"))
	if Cfg("ir", "carrier") != "grpc" || strings.Contains(y, "listen-tls") || Cfg("ir", "listen") != ":4443" {
		t.Errorf("local config not rolled back cleanly:\n%s", y)
	}
	if *restarts != 2 {
		t.Errorf("restarts = %d, want 2", *restarts)
	}
}

func TestBondDelReverseFullReverse(t *testing.T) {
	dir, cl, restarts := bondRevSetup(t, "grpc+tls")
	for k, v := range map[string]string{
		"reverse":    "true",
		"listen":     `":4443"`,
		"listen-tls": `":31777"`,
	} {
		if err := SetValue("ir", k, v); err != nil {
			t.Fatal(err)
		}
	}

	if err := bondDelReverse("ir", "tls"); err != nil {
		t.Fatalf("bondDelReverse full-reverse: %v", err)
	}

	edits := cl.cmds["tunnel.edit"]
	if len(edits) != 1 {
		t.Fatalf("tunnel.edit calls = %d (%v), want 1", len(edits), edits)
	}
	if !reflect.DeepEqual(edits[0]["set"], map[string]string{"carrier": "grpc"}) {
		t.Fatalf("exit set = %v, want carrier=grpc", edits[0]["set"])
	}
	if !reflect.DeepEqual(edits[0]["drop"], []string{"peer-tls", "peer-grpc"}) {
		t.Fatalf("exit drop = %v, want [peer-tls peer-grpc]", edits[0]["drop"])
	}
	y := mustRead(filepath.Join(dir, "ir.yml"))
	if Cfg("ir", "carrier") != "grpc" || strings.Contains(y, "listen-tls") || Cfg("ir", "listen") != ":4443" {
		t.Errorf("local config not updated cleanly:\n%s", y)
	}
	if *restarts != 1 {
		t.Errorf("restarts = %d, want 1", *restarts)
	}
}

func TestBondDelReverseFullReversePromoteListenAndSync(t *testing.T) {
	dir, cl, restarts := bondRevSetup(t, "grpc+tls")
	for k, v := range map[string]string{
		"reverse":       "true",
		"listen":        `":4443"`,
		"listen-tls":    `":31777"`,
		"src-pool":      "2001:db8::4,192.0.2.9",
		"src-pool-mode": "active-backup",
	} {
		if err := SetValue("ir", k, v); err != nil {
			t.Fatal(err)
		}
	}

	if err := bondDelReverse("ir", "grpc"); err != nil {
		t.Fatalf("bondDelReverse grpc: %v", err)
	}

	edits := cl.cmds["tunnel.edit"]
	if len(edits) != 1 {
		t.Fatalf("tunnel.edit calls = %d (%v), want 1", len(edits), edits)
	}
	wantSet := map[string]string{
		"carrier": "tls",
		"peer":    "[2001:db8::4]:31777,192.0.2.9:31777",
	}
	if !reflect.DeepEqual(edits[0]["set"], wantSet) {
		t.Fatalf("exit set = %v, want %v", edits[0]["set"], wantSet)
	}
	if !reflect.DeepEqual(edits[0]["drop"], []string{"peer-grpc", "peer-tls"}) {
		t.Fatalf("exit drop = %v, want [peer-grpc peer-tls]", edits[0]["drop"])
	}
	y := mustRead(filepath.Join(dir, "ir.yml"))
	if Cfg("ir", "carrier") != "tls" || Cfg("ir", "listen") != ":31777" || strings.Contains(y, "listen-tls") {
		t.Errorf("local config did not promote listen-tls to listen:\n%s", y)
	}
	if *restarts != 1 {
		t.Errorf("restarts = %d, want 1", *restarts)
	}

	// Subsequent SyncReverseSrcPool must update peer on port 31777 and drop peer-tls.
	if _, err := SyncReverseSrcPool("ir"); err != nil {
		t.Fatalf("SyncReverseSrcPool after collapse: %v", err)
	}
	edits = cl.cmds["tunnel.edit"]
	if len(edits) != 2 {
		t.Fatalf("tunnel.edit calls after sync = %d (%v), want 2", len(edits), edits)
	}
	wantSyncSet := map[string]string{
		"peer":      "[2001:db8::4]:31777,192.0.2.9:31777",
		"peer-mode": "active-backup",
	}
	if !reflect.DeepEqual(edits[1]["set"], wantSyncSet) {
		t.Fatalf("sync set = %v, want %v", edits[1]["set"], wantSyncSet)
	}
	if !reflect.DeepEqual(edits[1]["drop"], []string{"peer-tls"}) {
		t.Fatalf("sync drop = %v, want [peer-tls]", edits[1]["drop"])
	}
}
