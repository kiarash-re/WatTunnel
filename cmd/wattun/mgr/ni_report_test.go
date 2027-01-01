package mgr

import "testing"

func TestReportFlags(t *testing.T) {
	defer niReset()
	for _, mode := range []string{"quick", "full", "matrix"} {
		for _, policy := range []string{"balanced", "gaming", "download", "upload", "stability", "bond"} {
			args := []string{"auto-test", "--report-mode", mode, "--rank-policy", policy, "t1"}
			if err := niParse(args[1:]); err != nil || NI.ReportMode != mode || NI.RankPolicy != policy || posNI(args, 0) != "t1" {
				t.Fatalf("%v: mode=%q policy=%q tunnel=%q err=%v", args, NI.ReportMode, NI.RankPolicy, posNI(args, 0), err)
			}
		}
	}
	for _, flag := range []string{"--report-mode=full", "--rank-policy=balanced"} {
		if err := niParse([]string{flag}); err != nil || NI.ReportMode != "full" || NI.RankPolicy != "balanced" {
			t.Fatalf("%s: mode=%q policy=%q err=%v", flag, NI.ReportMode, NI.RankPolicy, err)
		}
	}
	for _, args := range [][]string{{"--report-mode=fast"}, {"--rank-policy", "speed"}, {"--report-mode"}, {"--rank-policy"}} {
		if niParse(args) == nil {
			t.Errorf("accepted %v", args)
		}
	}
	if err := niParse([]string{"--policy", "speed"}); err != nil || NI.Policy != "speed" || NI.Pick != "best" || NI.ReportMode != "" || NI.RankPolicy != "" {
		t.Fatalf("legacy auto-test defaults changed: %+v, %v", NI, err)
	}
}
