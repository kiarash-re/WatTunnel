package mgr

import (
	"reflect"
	"testing"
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
