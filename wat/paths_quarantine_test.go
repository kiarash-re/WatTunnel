package wat

import (
	"encoding/json"
	"testing"
	"time"
)

func TestPoolQuarantineStats(t *testing.T) {
	ps := newPathSet([]string{"tcp@a", "tcp", "tcp@muted", "tcp@absent", "tcp@suspect", "tcp@expired"}, true, PathTimings{}, false)
	now := time.Now()
	for i := range ps.p {
		ps.p[i].state = pDead
		ps.p[i].nextProbe = now.Add(2750 * time.Millisecond)
	}
	ps.p[2].muted = true
	ps.p[3].present = false
	ps.p[4].state = pSuspect
	ps.p[5].nextProbe = now.Add(-time.Second)
	check := func(wantSecs float64) {
		t.Helper()
		for i, s := range ps.stats() {
			secs := 0.0
			if i == 0 {
				secs = wantSecs
			}
			if s.Quarantined != (secs > 0) || s.QuarantineSecs != secs {
				t.Errorf("%s: unexpected stats %+v", s.Name, s)
			}
			data, err := json.Marshal(s)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			if err := json.Unmarshal(data, &fields); err != nil {
				t.Fatal(err)
			}
			q, hasQ := fields["quarantined"]
			v, hasV := fields["quarantine_secs"]
			if secs > 0 {
				if q != true || v != secs {
					t.Errorf("wrong quarantine: %s", data)
				}
			} else if hasQ || hasV {
				t.Errorf("unexpected quarantine: %s", data)
			}
		}
	}
	check(3)
	ps.onAck(0, time.Millisecond)
	check(0)
}
