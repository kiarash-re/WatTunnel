package mgr

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBondPathsAutoIPPool(t *testing.T) {
	oldP, auto, helpers, active, stats, comp := P, p1IsAutoKharej, p1AutoHelpers, p1IsActive, p1Stats, p1CompanionOf
	defer func() {
		P, p1IsAutoKharej, p1AutoHelpers, p1IsActive, p1Stats, p1CompanionOf = oldP, auto, helpers, active, stats, comp
	}()
	dir := setTempConf(t)
	p1IsAutoKharej = func(string) bool { return true }
	p1AutoHelpers = func(string) []string { return []string{"pool-r"} }
	p1CompanionOf = func(string) string { return "" }
	p1IsActive = func(string) bool { return true }
	for _, kind := range []string{"src", "peer"} {
		t.Run(kind, func(t *testing.T) {
			cfg := "carrier: tcp\n" + kind + "-pool: 192.0.2.1,192.0.2.2,192.0.2.3,192.0.2.4\n"
			if err := os.WriteFile(filepath.Join(dir, "pool.yml"), []byte(cfg), 0600); err != nil {
				t.Fatal(err)
			}
			up := true
			p1Stats = func(n string) (map[string]any, error) {
				if n == "pool-r" {
					return map[string]any{"alive": up, "carriers": []any{
						map[string]any{"name": "tcp", "alive": up, "src_ip": "192.0.2.9"},
						map[string]any{"name": "udp", "src_ip": "192.0.2.10"},
					}}, nil
				}
				return map[string]any{"alive": up, "carriers": []any{
					map[string]any{"name": "tcp@192.0.2.1", "alive": up, "share": 1.0},
					map[string]any{"name": "tcp@192.0.2.2", "alive": up, "share": 0.0},
					map[string]any{"name": "tcp@192.0.2.3", "muted": true},
					map[string]any{"name": "tcp@192.0.2.4", "alive": false},
					map[string]any{"name": "icmp", "alive": false},
				}}, nil
			}
			mode, ps := BondPaths("pool")
			if mode != "active-backup" || len(ps) != 5 || !ps[0].Alive || ps[0].Share != "100" || !ps[1].Alive || ps[1].Share != "0" || !ps[2].Muted || ps[3].Alive || ps[3].Name != "tcp@192.0.2.4" || ps[4].Name != "r:tcp" || ps[4].SrcIP != "192.0.2.9" {
				t.Fatalf("%s %+v", mode, ps)
			}
			up = false
			ti := tinfo("pool")
			if ti.State != "down" || ti.LivePick != "" || ti.CarCount != 4 || len(ti.Cars) != 4 {
				t.Fatalf("%+v", ti)
			}
		})
	}
}

func TestBondPathsQuarantine(t *testing.T) {
	oldP, auto, helpers, active, stats, comp := P, p1IsAutoKharej, p1AutoHelpers, p1IsActive, p1Stats, p1CompanionOf
	defer func() {
		P, p1IsAutoKharej, p1AutoHelpers, p1IsActive, p1Stats, p1CompanionOf = oldP, auto, helpers, active, stats, comp
	}()
	dir := setTempConf(t)
	if err := os.WriteFile(filepath.Join(dir, "pool.yml"), []byte("carrier: tcp\nsrc-pool: 192.0.2.1,192.0.2.2,192.0.2.3,192.0.2.4\n"), 0600); err != nil {
		t.Fatal(err)
	}
	p1AutoHelpers = func(string) []string { return nil }
	p1CompanionOf = func(string) string { return "" }
	p1IsActive = func(string) bool { return true }
	p1Stats = func(string) (map[string]any, error) {
		return map[string]any{"alive": false, "carriers": []any{
			map[string]any{"name": "tcp@192.0.2.1", "alive": false},
			map[string]any{"name": "tcp@192.0.2.2", "alive": false, "quarantined": true},
			map[string]any{"name": "tcp@192.0.2.3", "quarantine_secs": 12.5},
			map[string]any{"name": "tcp@192.0.2.4", "state": "quarantined"},
			map[string]any{"name": "icmp", "quarantined": true},
		}}, nil
	}
	for _, isAuto := range []bool{false, true} {
		p1IsAutoKharej = func(string) bool { return isAuto }
		_, ps := BondPaths("pool")
		want := 5
		if isAuto {
			want = 4
		}
		if len(ps) != want || ps[0].Alive || ps[0].Quarantined || ps[0].QuarantineSecs != 0 || !ps[1].Quarantined || !ps[2].Quarantined || ps[2].QuarantineSecs != 12.5 || !ps[3].Quarantined {
			t.Fatalf("auto=%v paths=%+v", isAuto, ps)
		}
	}
}
