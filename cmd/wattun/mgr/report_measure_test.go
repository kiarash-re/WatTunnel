package mgr

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func reportTestPort(t *testing.T, h http.HandlerFunc) int {
	t.Helper()
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s.Listener.Addr().(*net.TCPAddr).Port
}

func TestReportMeasureQuick(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	mp := reportTestPort(t, func(w http.ResponseWriter, req *http.Request) {
		i := calls.Add(1)
		switch i {
		case 1, 3, 5:
			if req.URL.Path != "/stats" {
				t.Errorf("call %d: %s, want /stats", i, req.URL)
			}
			fmt.Fprint(w, []string{`{"quick_test_kib":64,"rtt_ms":20,"srtt_ms":999}`, `{"srtt_ms":32,"loss_pct":1.5}`, `{"rtt_ms":26,"loss_pct":1}`}[i/2])
		case 2, 4:
			q := req.URL.Query()
			dir := []string{"down", "up"}[i/2-1]
			if req.URL.Path != "/speedtest" || q.Get("dir") != dir || q.Get("kib") != "64" || q.Has("mb") || q.Get("streams") != "1" {
				t.Errorf("unexpected quick request: %s", req.URL)
			}
			fmt.Fprintf(w, `{"ok":true,"bytes":65536,"mb_per_s":%d,"mbit_per_s":%d}`, i, 8*i)
		default:
			t.Errorf("extra request: %s", req.URL)
		}
	})
	r := reportMeasure(t.Context(), mp, 0)
	if calls.Load() != 5 || !r.OK || r.State != "working" || r.Why != "" || r.Down != 2 || r.Up != 4 || r.RTT != 26 || r.Jitter != 9 || r.Loss != 1.5 {
		t.Fatalf("quick result: %+v (%d calls)", r, calls.Load())
	}
}

func TestReportMeasureOutcomes(t *testing.T) {
	const ok = `{"ok":true,"mb_per_s":2.5}`
	for _, tc := range []struct {
		name, down, up, stats string
		wantState, why        string
		wantDown, wantUp      float64
	}{
		{"download busy", "busy", ok, "{}", "partial", "down: HTTP 429 Too Many Requests speedtest already running", 0, 2.5},
		{"upload failed", ok, `{"ok":false,"error":"stream reset"}`, "{}", "partial", "up: stream reset", 2.5, 0},
		{"neither completed", "busy", `{"ok":false,"error":"no answer"}`, "{}", "connected", "up: no answer", 0, 0},
		{"malformed", "{", ok, "{}", "partial", "down: unexpected EOF", 0, 2.5},
		{"zero rate", ok, `{"ok":true}`, "{}", "partial", "up: no measured rate", 2.5, 0},
		{"slow", ok, `{"ok":true,"mb_per_s":0.1}`, "{}", "slow", "below 1 Mbit/s", 2.5, 0.1},
		{"loss", ok, ok, `{"loss_pct":6}`, "unstable", "loss 6.0%", 2.5, 2.5},
		{"stats unavailable", ok, ok, "busy", "working", "stats: HTTP 429", 2.5, 2.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mp := reportTestPort(t, func(w http.ResponseWriter, req *http.Request) {
				body := tc.stats
				if req.URL.Path == "/speedtest" {
					q := req.URL.Query()
					if q.Get("mb") != "8" || q.Has("kib") {
						t.Errorf("unexpected full request: %s", req.URL)
					}
					body = map[string]string{"up": tc.up, "down": tc.down}[q.Get("dir")]
				}
				if body == "busy" {
					http.Error(w, "speedtest already running", http.StatusTooManyRequests)
					return
				}
				fmt.Fprint(w, body)
			})
			r := reportMeasure(t.Context(), mp, 8)
			if !r.OK || r.State != tc.wantState || !strings.Contains(r.Why, tc.why) || r.Down != tc.wantDown || r.Up != tc.wantUp {
				t.Fatalf("unexpected result: %+v", r)
			}
		})
	}
}

func TestReportMeasureQuickWrongSize(t *testing.T) {
	mp := reportTestPort(t, func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/stats" {
			fmt.Fprint(w, `{"quick_test_kib":64}`)
			return
		}
		fmt.Fprint(w, `{"ok":true,"bytes":10485760,"mb_per_s":42}`)
	})
	r := reportMeasure(t.Context(), mp, 0)
	if !r.OK || r.State != "connected" || r.Down != 0 || r.Up != 0 || !strings.Contains(r.Why, "expected 64 KiB") {
		t.Fatalf("legacy response accepted as a quick check: %+v", r)
	}
}

func TestReportMeasureCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	mp := reportTestPort(t, func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/stats" {
			fmt.Fprint(w, "{}")
			return
		}
		if req.URL.Query().Get("dir") != "down" {
			t.Error("upload attempted after cancellation")
		}
		cancel()
		<-req.Context().Done()
	})
	r := reportMeasure(ctx, mp, 2)
	if !r.OK || r.State != "connected" || !strings.Contains(r.Why, "context canceled") {
		t.Fatalf("canceled probe: %+v", r)
	}
}

func TestReportTimeout(t *testing.T) {
	if reportTimeout(0, 0) >= reportTimeout(2, 0) || reportTimeout(2, 0) >= reportTimeout(2, 500) ||
		reportTimeout(2, 500) >= reportTimeout(32, 500) || reportTimeout(1024, 500) != 3*time.Minute {
		t.Error("deadline should increase with test size and RTT up to the engine limit")
	}
}
