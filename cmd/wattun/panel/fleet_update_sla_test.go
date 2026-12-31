package panel

import (
	"errors"
	"math"
	"slices"
	"testing"
	"time"
)

func TestTransientUpdateRefusal(t *testing.T) {
	if isTransientUpdateRefusal(nil) {
		t.Fatal("nil refusal")
	}
	for msg, want := range map[string]bool{"refused (code 4)": true, "too many commands too fast": true, "HTTP 409: busy": true, "timeout": false, "EOF": false, "HTTP 500": false, "code 40": false} {
		if isTransientUpdateRefusal(errors.New(msg)) != want {
			t.Errorf("unexpected classification for %q", msg)
		}
	}
}

type retryFleetBE struct {
	fakeBE
	calls, failures int
	msg             string
}

func (b *retryFleetBE) KharejCall(via, cmd string, args map[string]any) (map[string]any, string, error) {
	b.calls++
	if b.calls <= b.failures {
		return nil, b.msg, nil
	}
	return map[string]any{"to": "10.0.0"}, "", nil
}

func TestFleetUpdateRetry(t *testing.T) {
	oldWait, oldMax := fleetRetryWait, updateWaitMax
	defer func() { fleetRetryWait, updateWaitMax = oldWait, oldMax }()
	updateWaitMax = 0
	for _, tc := range []struct {
		name, msg string
		failures  int
		waits     []time.Duration
		failed    bool
	}{
		{"rate", "code 4", 1, []time.Duration{8 * time.Second}, false},
		{"busy", "HTTP 409", 1, []time.Duration{8 * time.Second}, false},
		{"persistent", "code 4", 4, []time.Duration{8 * time.Second, 16 * time.Second}, true},
		{"lost reply", "EOF", 1, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var waits []time.Duration
			fleetRetryWait = func(d time.Duration) { waits = append(waits, d) }
			s, _ := newTestServer(t, "")
			b := &retryFleetBE{failures: tc.failures, msg: tc.msg}
			s.be = b
			s.kh = []Kharej{{Host: "a.example.org", Identity: "shared", Online: true, Link: "a", Via: []string{"a"}, Version: "9.0.1", Caps: "full"}}
			views := []entryView{{Label: "Primary", Online: true, entrySnapshot: entrySnapshot{Host: Host{Version: "10.0.0"}, Kharej: s.kh}}}
			err := s.updateFleet(views, "owner", t.Logf)
			if (err != nil) != tc.failed || b.calls != len(tc.waits)+1 || !slices.Equal(waits, tc.waits) {
				t.Fatalf("calls=%d waits=%v err=%v", b.calls, waits, err)
			}
		})
	}
}

func TestWatchdogSLA(t *testing.T) {
	now := time.Unix(1800000000, 0)
	end := now.Unix()
	for _, tc := range []struct {
		name                 string
		age, start, duration int64
		day, week            float64
		count, count7        int
	}{
		{"healthy", 200, 0, 0, 100, 100, 0, 0},
		{"recent", 200, 2, 1, 95.8, 99.4, 1, 1},
		{"older", 200, 72, 2, 100, 98.8, 0, 1},
		{"new", 2, 0, 0, 100, 100, 0, 0},
		{"boundary", 200, 169, 2, 100, 99.4, 0, 1},
		{"unseen", 0, 0, 0, 100, 0, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := watchdog{since: map[string]int64{}}
			if tc.age > 0 {
				w.since["a"] = end - tc.age*3600
			}
			if tc.duration > 0 {
				start := end - tc.start*3600
				w.past = []outage{{Tunnel: "a", Start: start, End: start + tc.duration*3600}}
			}
			r := w.summary([]string{"a"}, now)[0]
			if math.Round(r.UptimePc*10)/10 != tc.day || r.UpPct7d != tc.week || r.Outages != tc.count || r.Outages7d != tc.count7 {
				t.Fatalf("unexpected summary %+v", r)
			}
		})
	}
}
